// Package client is a thin, hand-written HTTP client for the Closient
// Management API.
//
// It deliberately covers only the endpoints the Terraform provider needs
// rather than the whole surface: the provider is the product here, and a
// generated full-surface SDK is a separate project. Every method maps 1:1 onto
// a documented operation in the Closient Management API's OpenAPI
// specification.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DefaultBaseURL is the production Closient API host. It matches the `servers`
// entry in every committed public OpenAPI spec.
const DefaultBaseURL = "https://www.closient.com"

// defaultTimeout bounds a single request. Catalog writes (product create with
// ingredient parsing) are the slowest documented operation, so this is
// deliberately generous rather than snappy.
const defaultTimeout = 60 * time.Second

// apiKeyHeader is the header the Closient API authenticates API keys with.
// Keys are formatted `csb_<body>_<checksum>`.
const apiKeyHeader = "X-API-Key"

// Client talks to one Closient deployment with one API key.
type Client struct {
	baseURL    *url.URL
	apiKey     string
	userAgent  string
	httpClient *http.Client

	// now is the clock, injectable so tests can pin the sunset arithmetic.
	now          func() time.Time
	deprecations deprecationState
}

// deprecationState is the warn-once bookkeeping for the deprecation contract.
type deprecationState struct {
	mu           sync.Mutex
	seen         map[string]struct{}
	pending      []DeprecationNotice
	majorNoticed bool
}

// WithClock replaces the clock used for sunset arithmetic (tests only).
func WithClock(now func() time.Time) Option {
	return func(c *Client) { c.now = now }
}

func (c *Client) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// Option customises a Client at construction time.
type Option func(*Client)

// WithHTTPClient replaces the underlying *http.Client. Used by the unit tests
// to point at an httptest.Server, and available to callers that need a custom
// transport (proxy, mTLS, instrumentation).
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *Client) { c.httpClient = httpClient }
}

// WithUserAgent sets the User-Agent sent on every request.
func WithUserAgent(userAgent string) Option {
	return func(c *Client) { c.userAgent = userAgent }
}

// New builds a Client. baseURL may be empty, in which case DefaultBaseURL is
// used. An empty apiKey is rejected here rather than deferred to the first 401
// so that provider configuration fails with a useful message.
func New(baseURL, apiKey string, options ...Option) (*Client, error) {
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("an API key is required")
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}

	parsed, err := url.Parse(strings.TrimSuffix(baseURL, "/"))
	if err != nil {
		return nil, fmt.Errorf("invalid base URL %q: %w", baseURL, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("invalid base URL %q: scheme must be http or https", baseURL)
	}
	if parsed.Host == "" {
		return nil, fmt.Errorf("invalid base URL %q: no host", baseURL)
	}

	c := &Client{
		baseURL:    parsed,
		apiKey:     apiKey,
		userAgent:  "terraform-provider-closient",
		httpClient: &http.Client{Timeout: defaultTimeout},
	}
	for _, option := range options {
		option(c)
	}
	return c, nil
}

// apiKeyContextKey carries a per-request API key override (see WithRequestAPIKey).
type apiKeyContextKey struct{}

// WithRequestAPIKey returns a context whose requests authenticate with apiKey
// instead of the client's own key. An API key acts only on the organization it
// belongs to, so an organization the provider's key creates can be read,
// changed and removed only with the founding key the create call returned.
// An empty apiKey leaves the client's own key in force.
func WithRequestAPIKey(ctx context.Context, apiKey string) context.Context {
	if strings.TrimSpace(apiKey) == "" {
		return ctx
	}
	return context.WithValue(ctx, apiKeyContextKey{}, apiKey)
}

func (c *Client) requestAPIKey(ctx context.Context) string {
	if override, ok := ctx.Value(apiKeyContextKey{}).(string); ok && override != "" {
		return override
	}
	return c.apiKey
}

// BaseURL returns the resolved base URL, for diagnostics.
func (c *Client) BaseURL() string { return c.baseURL.String() }

// do issues one request and decodes a 2xx JSON body into out (which may be
// nil for endpoints whose success body is not needed).
//
// body may be nil for GET/DELETE-without-payload. A non-2xx status is always
// converted into an *APIError — the caller never has to inspect the raw
// response. This is the one place status handling lives, so "break loudly"
// holds for every endpoint: nothing here swallows a failure.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	endpoint := *c.baseURL
	endpoint.Path = strings.TrimSuffix(endpoint.Path, "/") + path
	if len(query) > 0 {
		endpoint.RawQuery = query.Encode()
	}

	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding request body for %s %s: %w", method, path, err)
		}
		reader = bytes.NewReader(encoded)
	}

	request, err := http.NewRequestWithContext(ctx, method, endpoint.String(), reader)
	if err != nil {
		return fmt.Errorf("building request for %s %s: %w", method, path, err)
	}
	request.Header.Set(apiKeyHeader, c.requestAPIKey(ctx))
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := c.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = response.Body.Close() }()

	payload, err := io.ReadAll(response.Body)
	if err != nil {
		return fmt.Errorf("reading response body for %s %s: %w", method, path, err)
	}

	// Deprecation, Sunset and Link headers ride on success and error responses
	// alike, so they are inspected before the status is acted on. A retired
	// endpoint surfaces as a *SunsetError (which unwraps to the *APIError for
	// a non-2xx status).
	var apiError *APIError
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		apiError = newAPIError(method, path, response.StatusCode, payload)
	}
	if sunsetError := c.observeResponse(ctx, method, path, request.URL, response, apiError); sunsetError != nil {
		return sunsetError
	}
	if apiError != nil {
		return apiError
	}

	if out == nil || len(bytes.TrimSpace(payload)) == 0 {
		return nil
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return fmt.Errorf("decoding response body for %s %s: %w", method, path, err)
	}
	return nil
}

// PaginationMeta is the page envelope every paginated Closient list endpoint
// returns alongside `data`.
type PaginationMeta struct {
	Page        int  `json:"page"`
	PageSize    int  `json:"page_size"`
	TotalCount  int  `json:"total_count"`
	TotalPages  int  `json:"total_pages"`
	HasNext     bool `json:"has_next"`
	HasPrevious bool `json:"has_previous"`
}

// maxPageSize is the documented per-endpoint cap on `page_size`.
const maxPageSize = 100
