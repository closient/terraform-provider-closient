package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// This file implements the client half of the API deprecation contract:
// the server marks a deprecated operation with
//
//	Deprecation: @<unix seconds>                       (RFC 9745)
//	Sunset: <HTTP-date>                                (RFC 8594)
//	Link: <...>; rel="deprecation", <...>; rel="sunset",
//	      <...>; rel="successor-version"               (RFC 8288)
//	Closient-API-Version: 1.0.0                        (every response)
//
// and, after the sunset, answers 410 Gone with all of them still attached.
// Every response passes through Client.do, so parsing lives there: success and
// error responses alike are inspected.

const (
	// quietDeprecationsEnvVar silences deprecation *warnings* only. It never
	// hides the error returned once an endpoint has been retired.
	quietDeprecationsEnvVar = "CLOSIENT_QUIET_DEPRECATIONS"

	// supportedAPIMajor is the Closient API major version this client was
	// built against. A server reporting a greater major gets a one-time notice.
	supportedAPIMajor = 1

	// sunsetEscalationWindow is how close to the sunset a warning turns loud.
	sunsetEscalationWindow = 30 * 24 * time.Hour

	apiVersionHeader = "Closient-API-Version"

	upgradeHint = "Upgrade terraform-provider-closient to the latest release."
)

// NoticeKind distinguishes the notices the client can raise.
type NoticeKind int

const (
	// NoticeDeprecated is a deprecated endpoint whose sunset is not imminent
	// (or unknown).
	NoticeDeprecated NoticeKind = iota
	// NoticeSunsetImminent is a deprecated endpoint within the escalation
	// window of its sunset.
	NoticeSunsetImminent
	// NoticeSunsetPassed is an endpoint whose Sunset date is already past but
	// which still answered (the server keeps serving after the sunset), so the
	// call may have taken effect: a loud warning, never an error.
	NoticeSunsetPassed
	// NoticeNewerAPIMajor is a server running a newer API major version than
	// this client was built for.
	NoticeNewerAPIMajor
)

// DeprecationNotice is one warning for the practitioner.
type DeprecationNotice struct {
	Kind   NoticeKind
	Method string
	Path   string

	// Deprecated is when the endpoint was (or will be) deprecated; zero when
	// the server did not say.
	Deprecated time.Time
	// Sunset is when the endpoint is (or was) retired; zero when absent or
	// malformed.
	Sunset time.Time
	// SunsetMalformed holds the raw Sunset value when it could not be parsed.
	SunsetMalformed string
	// DaysUntilSunset is the whole days left (rounded up); meaningful only
	// when Sunset is non-zero.
	DaysUntilSunset int

	// Migration is the migration guide (Link rel="deprecation", falling back
	// to rel="sunset"). Successor is Link rel="successor-version". Both are
	// absolute URLs.
	Migration string
	Successor string

	// ServerAPIVersion is the Closient-API-Version value, set on
	// NoticeNewerAPIMajor.
	ServerAPIVersion string

	now time.Time
}

// Endpoint renders "METHOD /path".
func (n DeprecationNotice) Endpoint() string { return n.Method + " " + n.Path }

// Summary is the one-line title used for the diagnostic.
func (n DeprecationNotice) Summary() string {
	switch n.Kind {
	case NoticeNewerAPIMajor:
		return "Closient API is newer than this provider supports"
	case NoticeSunsetPassed:
		return fmt.Sprintf("Closient API SUNSET PASSED on %s: %s", formatDate(n.Sunset), n.Endpoint())
	case NoticeSunsetImminent:
		return fmt.Sprintf("Closient API SUNSET IN %d DAYS: %s", n.DaysUntilSunset, n.Endpoint())
	default:
		return "Closient API deprecation: " + n.Endpoint()
	}
}

// Detail is the full explanation.
func (n DeprecationNotice) Detail() string {
	if n.Kind == NoticeNewerAPIMajor {
		return fmt.Sprintf("The Closient server reports API version %s, but this provider was built for API major "+
			"version %d. Some resources may be missing or behave differently. %s",
			n.ServerAPIVersion, supportedAPIMajor, upgradeHint)
	}

	var parts []string
	switch {
	case n.Deprecated.IsZero():
		parts = append(parts, fmt.Sprintf("%s is deprecated (deprecation date unknown).", n.Endpoint()))
	case n.Deprecated.After(n.now):
		parts = append(parts, fmt.Sprintf("%s is deprecated as of %s.", n.Endpoint(), formatDate(n.Deprecated)))
	default:
		parts = append(parts, fmt.Sprintf("%s has been deprecated since %s.", n.Endpoint(), formatDate(n.Deprecated)))
	}
	switch {
	case n.SunsetMalformed != "":
		parts = append(parts, fmt.Sprintf("The server sent a Sunset value this provider could not parse (%q), "+
			"so the sunset date is unknown.", n.SunsetMalformed))
	case n.Kind == NoticeSunsetPassed:
		parts = append(parts, fmt.Sprintf("Its sunset date, %s, has passed (sunset passed). The server is still "+
			"answering, but it can stop at any time.", formatDate(n.Sunset)))
	case !n.Sunset.IsZero():
		parts = append(parts, fmt.Sprintf("It will be retired on %s (%s).", formatDate(n.Sunset), daysPhrase(n.DaysUntilSunset)))
	}
	if n.Successor != "" {
		parts = append(parts, "Use "+n.Successor+" instead.")
	}
	if n.Migration != "" {
		parts = append(parts, "Migration guide: "+n.Migration+".")
	}
	parts = append(parts, upgradeHint)
	return strings.Join(parts, " ")
}

func (n DeprecationNotice) logFields() map[string]any {
	fields := map[string]any{"method": n.Method, "path": n.Path}
	if !n.Deprecated.IsZero() {
		fields["deprecated_since"] = formatDate(n.Deprecated)
	}
	if !n.Sunset.IsZero() {
		fields["sunset"] = formatDate(n.Sunset)
		fields["days_until_sunset"] = n.DaysUntilSunset
	}
	if n.Migration != "" {
		fields["migration"] = n.Migration
	}
	if n.Successor != "" {
		fields["successor"] = n.Successor
	}
	if n.ServerAPIVersion != "" {
		fields["server_api_version"] = n.ServerAPIVersion
	}
	return fields
}

// SunsetError is returned when an endpoint has been retired: the server
// answered 410 Gone with deprecation headers. It is never quieted. A non-410
// response past its Sunset is a loud warning, not this error.
type SunsetError struct {
	Method string
	Path   string
	// Sunset is zero when the server did not give a usable date.
	Sunset    time.Time
	Migration string
	Successor string
	// ServerMajorNewer is set when the server's API major exceeds the one
	// this client was built for.
	ServerMajorNewer bool
	// Cause is the underlying API error for a non-2xx response; nil when the
	// retired endpoint nevertheless answered 2xx.
	Cause *APIError
}

func (e *SunsetError) Error() string {
	var message strings.Builder
	if e.Sunset.IsZero() {
		fmt.Fprintf(&message, "%s %s has been retired (the server gave no sunset date).", e.Method, e.Path)
	} else {
		fmt.Fprintf(&message, "%s %s was retired on %s.", e.Method, e.Path, formatDate(e.Sunset))
	}
	if e.Successor != "" {
		message.WriteString(" Use " + e.Successor + " instead.")
	}
	if e.Migration != "" {
		message.WriteString(" Migration guide: " + e.Migration + ".")
	}
	message.WriteString(" " + upgradeHint)
	if e.ServerMajorNewer {
		message.WriteString(" The server runs a newer API major version than this provider supports.")
	}
	return message.String()
}

// Unwrap exposes the API error so IsNotFound, IsUnauthorized and friends keep
// working through a SunsetError.
func (e *SunsetError) Unwrap() error {
	if e.Cause == nil {
		return nil
	}
	return e.Cause
}

// IsSunset reports whether err is a retired-endpoint error.
func IsSunset(err error) bool {
	var sunsetError *SunsetError
	return errors.As(err, &sunsetError)
}

// TakeNotices returns the notices raised since the last call and clears them.
// The provider appends them to Terraform diagnostics so a practitioner sees
// them without TF_LOG set.
func (c *Client) TakeNotices() []DeprecationNotice {
	c.deprecations.mu.Lock()
	defer c.deprecations.mu.Unlock()
	pending := c.deprecations.pending
	c.deprecations.pending = nil
	return pending
}

// observeResponse inspects the deprecation headers of one response. It queues
// and logs a notice the first time a (method, path) is seen, and returns a
// *SunsetError when the endpoint is retired.
func (c *Client) observeResponse(ctx context.Context, method, path string, requestURL *url.URL, response *http.Response, apiError *APIError) error {
	now := c.clock()
	state := &c.deprecations

	serverVersion := strings.TrimSpace(response.Header.Get(apiVersionHeader))
	newerMajor := majorExceedsSupported(serverVersion)
	if newerMajor {
		state.mu.Lock()
		first := !state.majorNoticed
		state.majorNoticed = true
		state.mu.Unlock()
		if first && !quietDeprecations() {
			c.raise(ctx, DeprecationNotice{
				Kind: NoticeNewerAPIMajor, Method: method, Path: path,
				ServerAPIVersion: serverVersion, now: now,
			})
		}
	}

	deprecationHeader := strings.TrimSpace(response.Header.Get("Deprecation"))
	sunsetHeader := strings.TrimSpace(response.Header.Get("Sunset"))
	signalled := deprecationHeader != "" || sunsetHeader != ""
	if !signalled {
		return nil
	}

	notice := DeprecationNotice{Method: method, Path: path, now: now}
	if deprecationHeader != "" {
		if date, ok := parseDeprecationDate(deprecationHeader); ok {
			notice.Deprecated = date
		}
	}
	if sunsetHeader != "" {
		if date, err := http.ParseTime(sunsetHeader); err == nil {
			notice.Sunset = date
			notice.DaysUntilSunset = ceilDays(date.Sub(now))
		} else {
			notice.SunsetMalformed = sunsetHeader
		}
	}
	for _, link := range parseLinkHeader(response.Header.Values("Link"), requestURL) {
		switch {
		case link.hasRel("successor-version") && notice.Successor == "":
			notice.Successor = link.Target
		case link.hasRel("deprecation") && notice.Migration == "":
			notice.Migration = link.Target
		}
	}
	if notice.Migration == "" {
		for _, link := range parseLinkHeader(response.Header.Values("Link"), requestURL) {
			if link.hasRel("sunset") {
				notice.Migration = link.Target
				break
			}
		}
	}

	// Only a 410 is a retirement error. A non-410 response past its Sunset
	// was served (the create or update may have applied), so an error would
	// leave Terraform state out of sync with reality: warn instead.
	if response.StatusCode == http.StatusGone {
		return &SunsetError{
			Method: method, Path: path, Sunset: notice.Sunset,
			Migration: notice.Migration, Successor: notice.Successor,
			ServerMajorNewer: newerMajor, Cause: apiError,
		}
	}

	switch {
	case !notice.Sunset.IsZero() && !notice.Sunset.After(now):
		notice.Kind = NoticeSunsetPassed
	case !notice.Sunset.IsZero() && notice.Sunset.Sub(now) <= sunsetEscalationWindow:
		notice.Kind = NoticeSunsetImminent
	}

	key := method + " " + path
	state.mu.Lock()
	_, seen := state.seen[key]
	if state.seen == nil {
		state.seen = map[string]struct{}{}
	}
	state.seen[key] = struct{}{}
	state.mu.Unlock()
	if !seen && !quietDeprecations() {
		c.raise(ctx, notice)
	}
	return nil
}

// raise logs a notice and queues it for the diagnostics.
func (c *Client) raise(ctx context.Context, notice DeprecationNotice) {
	c.deprecations.mu.Lock()
	c.deprecations.pending = append(c.deprecations.pending, notice)
	c.deprecations.mu.Unlock()
	tflog.Warn(ctx, notice.Summary(), notice.logFields())
}

func quietDeprecations() bool {
	value := strings.TrimSpace(os.Getenv(quietDeprecationsEnvVar))
	switch strings.ToLower(value) {
	case "", "0", "false":
		return false
	default:
		return true
	}
}

// parseDeprecationDate parses an RFC 9651 Date structured field: "@" followed
// by an integer (optionally negative). A fraction, an HTTP-date from older
// drafts, "true" or garbage is not a valid Date: the caller still treats the
// endpoint as deprecated, with the date unknown.
func parseDeprecationDate(value string) (time.Time, bool) {
	if !strings.HasPrefix(value, "@") {
		return time.Time{}, false
	}
	digits := strings.TrimPrefix(value, "@")
	body := strings.TrimPrefix(digits, "-")
	if body == "" {
		return time.Time{}, false
	}
	for _, character := range body {
		if character < '0' || character > '9' {
			return time.Time{}, false
		}
	}
	seconds, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(seconds, 0).UTC(), true
}

// majorExceedsSupported reports whether a Closient-API-Version value such as
// "2.1.0" has a major greater than supportedAPIMajor.
func majorExceedsSupported(version string) bool {
	major, _, _ := strings.Cut(version, ".")
	value, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(major), "v"))
	return err == nil && value > supportedAPIMajor
}

func ceilDays(duration time.Duration) int {
	if duration <= 0 {
		return 0
	}
	days := int(duration / (24 * time.Hour))
	if duration%(24*time.Hour) != 0 {
		days++
	}
	return days
}

func daysPhrase(days int) string {
	switch days {
	case 0:
		return "sunset passed"
	case 1:
		return "1 day left"
	default:
		return fmt.Sprintf("%d days left", days)
	}
}

func formatDate(value time.Time) string { return value.UTC().Format(time.DateOnly) }

// linkValue is one RFC 8288 link-value.
type linkValue struct {
	// Target is the URI reference resolved against the request URL.
	Target string
	// Rels are the lower-cased relation types of the first rel parameter.
	Rels []string
}

func (l linkValue) hasRel(rel string) bool {
	for _, candidate := range l.Rels {
		if candidate == rel {
			return true
		}
	}
	return false
}

// parseLinkHeader parses every Link header line per RFC 8288: comma-separated
// link-values, each "<uri-reference>" followed by ";"-separated parameters.
// A comma inside <...> or a quoted string is not a separator; rel may be a
// token or quoted and may hold several space-separated relation types.
// Malformed link-values are skipped without losing the well-formed ones.
func parseLinkHeader(values []string, base *url.URL) []linkValue {
	input := strings.Join(values, ",")
	var links []linkValue
	position := 0
	for position < len(input) {
		for position < len(input) && (input[position] == ',' || input[position] == ' ' || input[position] == '\t') {
			position++
		}
		if position >= len(input) {
			break
		}
		if input[position] != '<' {
			position = skipToComma(input, position)
			continue
		}
		end := strings.IndexByte(input[position:], '>')
		if end < 0 {
			break
		}
		reference := input[position+1 : position+end]
		position += end + 1

		var rels []string
		relSeen := false
		for position < len(input) {
			for position < len(input) && (input[position] == ' ' || input[position] == '\t') {
				position++
			}
			if position >= len(input) || input[position] == ',' {
				break
			}
			if input[position] != ';' {
				position = skipToComma(input, position)
				break
			}
			position++
			for position < len(input) && (input[position] == ' ' || input[position] == '\t') {
				position++
			}
			nameStart := position
			for position < len(input) && !strings.ContainsRune("=;, \t", rune(input[position])) {
				position++
			}
			name := strings.ToLower(input[nameStart:position])
			var parameterValue string
			if position < len(input) && input[position] == '=' {
				position++
				parameterValue, position = readParameterValue(input, position)
			}
			if name == "rel" && !relSeen {
				relSeen = true
				rels = strings.Fields(strings.ToLower(parameterValue))
			}
		}

		parsed, err := url.Parse(strings.TrimSpace(reference))
		if err != nil {
			continue
		}
		target := parsed.String()
		if base != nil {
			target = base.ResolveReference(parsed).String()
		}
		links = append(links, linkValue{Target: target, Rels: rels})
	}
	return links
}

// readParameterValue reads a quoted-string (with backslash escapes) or a token
// starting at position, returning the value and the position after it.
func readParameterValue(input string, position int) (string, int) {
	if position < len(input) && input[position] == '"' {
		var value strings.Builder
		position++
		for position < len(input) {
			switch input[position] {
			case '\\':
				if position+1 < len(input) {
					value.WriteByte(input[position+1])
					position += 2
					continue
				}
				position++
			case '"':
				return value.String(), position + 1
			default:
				value.WriteByte(input[position])
				position++
			}
		}
		return value.String(), position
	}
	start := position
	for position < len(input) && !strings.ContainsRune(";, \t", rune(input[position])) {
		position++
	}
	return input[start:position], position
}

// skipToComma advances past a malformed link-value to the next comma that is
// outside a quoted string.
func skipToComma(input string, position int) int {
	inQuotes := false
	for position < len(input) {
		switch character := input[position]; {
		case character == '\\' && inQuotes:
			position++
		case character == '"':
			inQuotes = !inQuotes
		case character == ',' && !inQuotes:
			return position + 1
		}
		position++
	}
	return position
}
