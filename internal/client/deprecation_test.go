package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var testNow = time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)

func fixedClock() time.Time { return testNow }

func TestParseDeprecationDate(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		input string
		want  time.Time
		ok    bool
	}{
		"unix":            {"@1798761600", time.Unix(1798761600, 0).UTC(), true},
		"negative":        {"@-86400", time.Unix(-86400, 0).UTC(), true},
		"fraction":        {"@1798761600.5", time.Time{}, false},
		"boolean":         {"?1", time.Time{}, false},
		"true":            {"true", time.Time{}, false},
		"http date":       {"Thu, 01 Jul 2027 00:00:00 GMT", time.Time{}, false},
		"bare at":         {"@", time.Time{}, false},
		"plus sign":       {"@+5", time.Time{}, false},
		"garbage":         {"@abc", time.Time{}, false},
		"overflow":        {"@99999999999999999999999", time.Time{}, false},
		"no at":           {"1798761600", time.Time{}, false},
		"double negative": {"@--5", time.Time{}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, ok := parseDeprecationDate(tc.input)
			if ok != tc.ok || !got.Equal(tc.want) {
				t.Fatalf("parseDeprecationDate(%q) = %v, %v; want %v, %v", tc.input, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestParseLinkHeader(t *testing.T) {
	t.Parallel()
	base, _ := url.Parse("https://www.closient.com/billing/api/v1/thing?x=1")
	cases := map[string]struct {
		input []string
		want  []linkValue
	}{
		"contract example": {
			[]string{`<https://docs.closient.com/api-versioning#a>; rel="deprecation", <https://docs.closient.com/api-versioning>; rel="sunset", </billing/api/v1/new>; rel="successor-version"`},
			[]linkValue{
				{"https://docs.closient.com/api-versioning#a", []string{"deprecation"}},
				{"https://docs.closient.com/api-versioning", []string{"sunset"}},
				{"https://www.closient.com/billing/api/v1/new", []string{"successor-version"}},
			},
		},
		"comma inside uri": {
			[]string{`<https://example.com/a,b>; rel=next, <https://example.com/c>; rel=sunset`},
			[]linkValue{{"https://example.com/a,b", []string{"next"}}, {"https://example.com/c", []string{"sunset"}}},
		},
		"comma inside quoted title": {
			[]string{`<https://example.com/a>; title="one, two"; rel="deprecation", <https://example.com/b>; rel=next`},
			[]linkValue{{"https://example.com/a", []string{"deprecation"}}, {"https://example.com/b", []string{"next"}}},
		},
		"multiple rels": {
			[]string{`<https://example.com/a>; rel="Next Deprecation"`},
			[]linkValue{{"https://example.com/a", []string{"next", "deprecation"}}},
		},
		"escaped quote": {
			[]string{`<https://example.com/a>; title="say \"hi, there\""; rel="sunset"`},
			[]linkValue{{"https://example.com/a", []string{"sunset"}}},
		},
		"multiple header lines": {
			[]string{`<https://example.com/a>; rel="sunset"`, `<https://example.com/b>; rel="deprecation"`},
			[]linkValue{{"https://example.com/a", []string{"sunset"}}, {"https://example.com/b", []string{"deprecation"}}},
		},
		"relative resolved": {
			[]string{`<other>; rel="successor-version"`},
			[]linkValue{{"https://www.closient.com/billing/api/v1/other", []string{"successor-version"}}},
		},
		"malformed entry skipped": {
			[]string{`garbage here, <https://example.com/a>; rel="sunset"`},
			[]linkValue{{"https://example.com/a", []string{"sunset"}}},
		},
		"no rel": {
			[]string{`<https://example.com/a>`},
			[]linkValue{{"https://example.com/a", nil}},
		},
		"empty": {[]string{""}, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := parseLinkHeader(tc.input, base)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseLinkHeader(%q)\n got %+v\nwant %+v", tc.input, got, tc.want)
			}
		})
	}
}

// deprecatedServer answers every request with the given headers and status.
func deprecatedServer(t *testing.T, status int, headers map[string]string, calls *atomic.Int32) *Client {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls != nil {
			calls.Add(1)
		}
		for key, value := range headers {
			w.Header().Set(key, value)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"detail":"body"}`))
	})
	c, _ := newTestClient(t, handler)
	c.now = fixedClock
	return c
}

func daysFromNow(days float64) string {
	return testNow.Add(time.Duration(days * float64(24*time.Hour))).Format(http.TimeFormat)
}

func TestNoHeadersRaisesNothing(t *testing.T) {
	c := deprecatedServer(t, 200, map[string]string{"Closient-API-Version": "1.0.0"}, nil)
	if err := c.do(context.Background(), "GET", "/x", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if notices := c.TakeNotices(); len(notices) != 0 {
		t.Fatalf("expected no notices, got %+v", notices)
	}
}

func TestDeprecatedResponseWarnsWithDetails(t *testing.T) {
	c := deprecatedServer(t, 200, map[string]string{
		"Deprecation": "@1830297600",
		"Sunset":      daysFromNow(90),
		"Link":        `<https://docs.closient.com/v>; rel="deprecation", </new/path>; rel="successor-version"`,
	}, nil)
	if err := c.do(context.Background(), "POST", "/old", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	notices := c.TakeNotices()
	if len(notices) != 1 {
		t.Fatalf("want 1 notice, got %d", len(notices))
	}
	notice := notices[0]
	if notice.Kind != NoticeDeprecated || notice.DaysUntilSunset != 90 {
		t.Fatalf("unexpected notice %+v", notice)
	}
	detail := notice.Detail()
	for _, want := range []string{"POST /old", "deprecated as of 2028-01-01", "90 days left", "/new/path", "https://docs.closient.com/v", "Upgrade"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail missing %q: %s", want, detail)
		}
	}
}

func TestPastDeprecationDateSaysSince(t *testing.T) {
	c := deprecatedServer(t, 200, map[string]string{"Deprecation": "@1600000000"}, nil)
	_ = c.do(context.Background(), "GET", "/x", nil, nil, nil)
	detail := c.TakeNotices()[0].Detail()
	if !strings.Contains(detail, "has been deprecated since 2020-09-13") {
		t.Fatalf("unexpected detail: %s", detail)
	}
}

func TestUnknownDeprecationValueStillWarns(t *testing.T) {
	for _, value := range []string{"true", "Thu, 01 Jul 2027 00:00:00 GMT", "@1.5", "junk"} {
		c := deprecatedServer(t, 200, map[string]string{"Deprecation": value}, nil)
		_ = c.do(context.Background(), "GET", "/x", nil, nil, nil)
		notices := c.TakeNotices()
		if len(notices) != 1 || !strings.Contains(notices[0].Detail(), "deprecation date unknown") {
			t.Fatalf("value %q: unexpected notices %+v", value, notices)
		}
	}
}

func TestSunsetWithoutDeprecationWarns(t *testing.T) {
	c := deprecatedServer(t, 200, map[string]string{"Sunset": daysFromNow(60)}, nil)
	_ = c.do(context.Background(), "GET", "/x", nil, nil, nil)
	notices := c.TakeNotices()
	if len(notices) != 1 || notices[0].DaysUntilSunset != 60 {
		t.Fatalf("unexpected notices %+v", notices)
	}
}

func TestMalformedSunsetWarnsAboutTheValue(t *testing.T) {
	c := deprecatedServer(t, 200, map[string]string{"Deprecation": "@1798761600", "Sunset": "next tuesday"}, nil)
	if err := c.do(context.Background(), "GET", "/x", nil, nil, nil); err != nil {
		t.Fatalf("a malformed Sunset must not fail the call: %v", err)
	}
	detail := c.TakeNotices()[0].Detail()
	if !strings.Contains(detail, `"next tuesday"`) || !strings.Contains(detail, "sunset date is unknown") {
		t.Fatalf("unexpected detail: %s", detail)
	}
}

func TestObsoleteSunsetDateFormatsAccepted(t *testing.T) {
	for name, value := range map[string]string{
		"rfc850":  "Thursday, 01-Jul-27 00:00:00 GMT",
		"asctime": "Thu Jul  1 00:00:00 2027",
	} {
		t.Run(name, func(t *testing.T) {
			c := deprecatedServer(t, 200, map[string]string{"Sunset": value}, nil)
			_ = c.do(context.Background(), "GET", "/x", nil, nil, nil)
			notices := c.TakeNotices()
			if len(notices) != 1 || notices[0].SunsetMalformed != "" || notices[0].DaysUntilSunset != 30 {
				t.Fatalf("unexpected notices %+v", notices)
			}
		})
	}
}

func TestWarnsOncePerMethodAndPath(t *testing.T) {
	var calls atomic.Int32
	c := deprecatedServer(t, 200, map[string]string{"Deprecation": "@1798761600"}, &calls)
	ctx := context.Background()
	_ = c.do(ctx, "GET", "/a", url.Values{"page": {"1"}}, nil, nil)
	_ = c.do(ctx, "GET", "/a", url.Values{"page": {"2"}}, nil, nil) // query string is not part of the key
	if got := len(c.TakeNotices()); got != 1 {
		t.Fatalf("same endpoint must warn once, got %d", got)
	}
	_ = c.do(ctx, "GET", "/b", nil, nil, nil)
	_ = c.do(ctx, "POST", "/a", nil, nil, nil)
	if got := len(c.TakeNotices()); got != 2 {
		t.Fatalf("a different path and a different method must each warn, got %d", got)
	}
	if calls.Load() != 4 {
		t.Fatalf("unexpected call count %d", calls.Load())
	}
}

func TestWarnsOnErrorResponsesToo(t *testing.T) {
	c := deprecatedServer(t, 404, map[string]string{"Deprecation": "@1798761600"}, nil)
	err := c.do(context.Background(), "GET", "/x", nil, nil, nil)
	if !IsNotFound(err) {
		t.Fatalf("expected the 404 to be preserved, got %v", err)
	}
	if len(c.TakeNotices()) != 1 {
		t.Fatal("expected a notice on a 404 carrying Deprecation")
	}
}

func TestEscalationThreshold(t *testing.T) {
	cases := map[string]struct {
		days float64
		want NoticeKind
	}{
		"29 days": {29, NoticeSunsetImminent},
		"30 days": {30, NoticeSunsetImminent},
		"31 days": {31, NoticeDeprecated},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := deprecatedServer(t, 200, map[string]string{"Deprecation": "@1798761600", "Sunset": daysFromNow(tc.days)}, nil)
			_ = c.do(context.Background(), "GET", "/x", nil, nil, nil)
			notice := c.TakeNotices()[0]
			if notice.Kind != tc.want {
				t.Fatalf("kind = %v, want %v", notice.Kind, tc.want)
			}
			if tc.want == NoticeSunsetImminent && !strings.Contains(notice.Summary(), "SUNSET IN") {
				t.Fatalf("escalated summary should be loud: %s", notice.Summary())
			}
		})
	}
}

func TestGoneAfterSunsetIsAnActionableError(t *testing.T) {
	c := deprecatedServer(t, 410, map[string]string{
		"Deprecation": "@1798761600",
		"Sunset":      daysFromNow(-10),
		"Link":        `<https://docs.closient.com/guide>; rel="sunset", </new/path>; rel="successor-version"`,
	}, nil)
	err := c.do(context.Background(), "DELETE", "/old/thing", nil, nil, nil)
	if !IsSunset(err) {
		t.Fatalf("expected SunsetError, got %T %v", err, err)
	}
	message := err.Error()
	for _, want := range []string{"DELETE /old/thing was retired on 2027-05-22", "/new/path instead", "Migration guide: https://docs.closient.com/guide", "Upgrade"} {
		if !strings.Contains(message, want) {
			t.Errorf("error missing %q: %s", want, message)
		}
	}
	var apiError *APIError
	if !errors.As(err, &apiError) || apiError.StatusCode != 410 {
		t.Fatalf("the 410 APIError should stay reachable through Unwrap, got %v", err)
	}
	if len(c.TakeNotices()) != 0 {
		t.Fatal("a retired endpoint raises an error, not a warning notice")
	}
}

func TestGoneWithoutDeprecationHeadersIsAnOrdinaryError(t *testing.T) {
	c := deprecatedServer(t, 410, nil, nil)
	err := c.do(context.Background(), "GET", "/x", nil, nil, nil)
	if IsSunset(err) {
		t.Fatalf("a plain 410 is not a retirement: %v", err)
	}
}

func TestSunsetInThePastOnNon410IsALoudWarningNotAnError(t *testing.T) {
	for _, status := range []int{200, 201, 404, 500} {
		c := deprecatedServer(t, status, map[string]string{"Deprecation": "@1798761600", "Sunset": daysFromNow(-3)}, nil)
		ctx := context.Background()
		err := c.do(ctx, "POST", "/x", nil, nil, nil)
		if IsSunset(err) {
			t.Fatalf("status %d: a served response past Sunset must not be a SunsetError: %v", status, err)
		}
		_ = c.do(ctx, "POST", "/x", nil, nil, nil)
		notices := c.TakeNotices()
		if len(notices) != 1 || notices[0].Kind != NoticeSunsetPassed {
			t.Fatalf("status %d: want one SunsetPassed notice (once per endpoint), got %+v", status, notices)
		}
		if want := "SUNSET PASSED on 2027-05-29"; !strings.Contains(notices[0].Summary(), want) {
			t.Fatalf("summary %q missing %q", notices[0].Summary(), want)
		}
	}
}

func TestSunsetPassedWarningIsQuietable(t *testing.T) {
	t.Setenv(quietDeprecationsEnvVar, "1")
	c := deprecatedServer(t, 200, map[string]string{"Sunset": daysFromNow(-1)}, nil)
	if err := c.do(context.Background(), "GET", "/x", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(c.TakeNotices()) != 0 {
		t.Fatal("quiet switch must suppress the SUNSET PASSED warning")
	}
}

func TestQuietSwitchQuietsWarningsOnly(t *testing.T) {
	for _, value := range []string{"1", "yes", "anything"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv(quietDeprecationsEnvVar, value)
			c := deprecatedServer(t, 200, map[string]string{"Deprecation": "@1798761600", "Sunset": daysFromNow(10)}, nil)
			if err := c.do(context.Background(), "GET", "/x", nil, nil, nil); err != nil {
				t.Fatal(err)
			}
			if len(c.TakeNotices()) != 0 {
				t.Fatal("quiet switch must suppress the warning")
			}
			gone := deprecatedServer(t, 410, map[string]string{"Deprecation": "@1798761600", "Sunset": daysFromNow(-1)}, nil)
			if err := gone.do(context.Background(), "GET", "/x", nil, nil, nil); !IsSunset(err) {
				t.Fatalf("quiet switch must never hide the retirement error, got %v", err)
			}
		})
	}
}

func TestQuietSwitchOffValuesDoNotQuiet(t *testing.T) {
	for _, value := range []string{"", "0", "false", "FALSE"} {
		t.Run("value="+value, func(t *testing.T) {
			t.Setenv(quietDeprecationsEnvVar, value)
			c := deprecatedServer(t, 200, map[string]string{"Deprecation": "@1798761600"}, nil)
			_ = c.do(context.Background(), "GET", "/x", nil, nil, nil)
			if len(c.TakeNotices()) != 1 {
				t.Fatalf("value %q must not quiet warnings", value)
			}
		})
	}
}

func TestNewerAPIMajorNoticedOnce(t *testing.T) {
	c := deprecatedServer(t, 200, map[string]string{"Closient-API-Version": "2.0.1"}, nil)
	ctx := context.Background()
	_ = c.do(ctx, "GET", "/a", nil, nil, nil)
	_ = c.do(ctx, "GET", "/b", nil, nil, nil)
	notices := c.TakeNotices()
	if len(notices) != 1 || notices[0].Kind != NoticeNewerAPIMajor || !strings.Contains(notices[0].Detail(), "2.0.1") {
		t.Fatalf("unexpected notices %+v", notices)
	}
	same := deprecatedServer(t, 200, map[string]string{"Closient-API-Version": "1.9.0"}, nil)
	_ = same.do(ctx, "GET", "/a", nil, nil, nil)
	if len(same.TakeNotices()) != 0 {
		t.Fatal("the supported major must not notice")
	}
}

func TestNewerAPIMajorMentionedInSunsetError(t *testing.T) {
	c := deprecatedServer(t, 410, map[string]string{"Deprecation": "@1", "Closient-API-Version": "2.0.0"}, nil)
	err := c.do(context.Background(), "GET", "/x", nil, nil, nil)
	if !strings.Contains(err.Error(), "newer API major version") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGoneWithDeprecationButNoSunsetDateIsRetired(t *testing.T) {
	c := deprecatedServer(t, 410, map[string]string{"Deprecation": "@1798761600"}, nil)
	err := c.do(context.Background(), "GET", "/x", nil, nil, nil)
	if !IsSunset(err) || !strings.Contains(err.Error(), "no sunset date") {
		t.Fatalf("expected a retirement error naming the missing date, got %v", err)
	}
}
