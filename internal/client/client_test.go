package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newTestClient wires a Client to an httptest server.
func newTestClient(t *testing.T, handler http.Handler) (*Client, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	c, err := New(server.URL, "csb_test_key")
	if err != nil {
		t.Fatalf("New() returned an unexpected error: %v", err)
	}
	return c, server
}

func TestNewRejectsMissingAPIKey(t *testing.T) {
	t.Parallel()

	for name, apiKey := range map[string]string{
		"empty":      "",
		"whitespace": "   ",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := New("https://www.closient.com", apiKey); err == nil {
				t.Fatal("expected an error for a blank API key, got nil")
			}
		})
	}
}

func TestNewRejectsUnusableBaseURL(t *testing.T) {
	t.Parallel()

	for name, baseURL := range map[string]string{
		"no scheme":     "www.closient.com",
		"wrong scheme":  "ftp://www.closient.com",
		"scheme only":   "https://",
		"malformed":     "https://exa mple.com/\x7f",
		"relative path": "/products",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := New(baseURL, "csb_test_key"); err == nil {
				t.Fatalf("expected an error for base URL %q, got nil", baseURL)
			}
		})
	}
}

func TestNewDefaultsBaseURL(t *testing.T) {
	t.Parallel()

	c, err := New("", "csb_test_key")
	if err != nil {
		t.Fatalf("New() returned an unexpected error: %v", err)
	}
	if c.BaseURL() != DefaultBaseURL {
		t.Fatalf("BaseURL() = %q, want %q", c.BaseURL(), DefaultBaseURL)
	}
}

func TestRequestsCarryTheAPIKeyHeader(t *testing.T) {
	t.Parallel()

	var seen http.Header
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		_, _ = io.WriteString(w, `{"id":"org","name":"Fernhollow (Demo)","country":"US","is_brand":true}`)
	}))

	if _, err := c.GetOrganization(context.Background(), "org"); err != nil {
		t.Fatalf("GetOrganization() returned an unexpected error: %v", err)
	}
	if got := seen.Get("X-API-Key"); got != "csb_test_key" {
		t.Fatalf("X-API-Key header = %q, want %q", got, "csb_test_key")
	}
	if got := seen.Get("Accept"); got != "application/json" {
		t.Fatalf("Accept header = %q, want application/json", got)
	}
}

// An organization the provider's key creates answers only to its founding
// key, so a per-request override must reach the wire, and an empty one must
// leave the client's own key in force.
func TestRequestAPIKeyOverridesTheClientKey(t *testing.T) {
	t.Parallel()

	var seen []string
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("X-API-Key"))
		_, _ = io.WriteString(w, `{"id":"org","name":"Fernhollow (Demo)","country":"US","is_brand":true}`)
	}))

	ctx := context.Background()
	for _, requestContext := range []context.Context{
		WithRequestAPIKey(ctx, "csb_founding_key"),
		WithRequestAPIKey(ctx, ""),
		ctx,
	} {
		if _, err := c.GetOrganization(requestContext, "org"); err != nil {
			t.Fatalf("GetOrganization() returned an unexpected error: %v", err)
		}
	}
	want := []string{"csb_founding_key", "csb_test_key", "csb_test_key"}
	if strings.Join(seen, ",") != strings.Join(want, ",") {
		t.Fatalf("X-API-Key headers = %v, want %v", seen, want)
	}
}

func TestCreateOrganizationReturnsTheFoundingKey(t *testing.T) {
	t.Parallel()

	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"id":"org1","name":"Fernhollow (Demo)","country":"US","is_brand":false,"api_key":"csb_founding_key"}`)
	}))

	created, err := c.CreateOrganization(context.Background(), OrganizationCreate{Name: "Fernhollow (Demo)", Country: "US"})
	if err != nil {
		t.Fatalf("CreateOrganization() returned an unexpected error: %v", err)
	}
	if created.APIKey != "csb_founding_key" || created.ID != "org1" {
		t.Fatalf("created = %+v, want id org1 with its founding key", created)
	}
}

func TestNonSuccessResponsesBecomeAPIErrors(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		status      int
		body        string
		wantMessage string
		wantIsNot   func(error) bool
	}{
		"ninja detail string": {
			status:      http.StatusNotFound,
			body:        `{"detail":"Product not found"}`,
			wantMessage: "Product not found",
			wantIsNot:   IsNotFound,
		},
		"errorout message": {
			status:      http.StatusForbidden,
			body:        `{"message":"You must be an OWNER or MANAGER"}`,
			wantMessage: "You must be an OWNER or MANAGER",
			wantIsNot:   IsUnauthorized,
		},
		"pydantic validation list": {
			status:      http.StatusUnprocessableEntity,
			body:        `{"detail":[{"loc":["body","payload","country"],"msg":"invalid country code"}]}`,
			wantMessage: "payload.country: invalid country code",
		},
		"conflict on existing gtin": {
			status:      http.StatusConflict,
			body:        `{"detail":"GTIN already exists"}`,
			wantMessage: "GTIN already exists",
			wantIsNot:   IsConflict,
		},
		"non-JSON body": {
			status:      http.StatusBadGateway,
			body:        `<html>gateway error</html>`,
			wantMessage: "",
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, test.body)
			}))

			_, err := c.GetOrganization(context.Background(), "org")
			if err == nil {
				t.Fatal("expected an error, got nil")
			}

			apiError, ok := err.(*APIError)
			if !ok {
				t.Fatalf("error type = %T, want *APIError", err)
			}
			if apiError.StatusCode != test.status {
				t.Errorf("StatusCode = %d, want %d", apiError.StatusCode, test.status)
			}
			if apiError.Message != test.wantMessage {
				t.Errorf("Message = %q, want %q", apiError.Message, test.wantMessage)
			}
			if apiError.Body != strings.TrimSpace(test.body) {
				t.Errorf("Body = %q, want the raw response preserved", apiError.Body)
			}
			if test.wantIsNot != nil && !test.wantIsNot(err) {
				t.Errorf("classification helper did not match status %d", test.status)
			}
		})
	}
}

func TestClassificationHelpersRejectOtherStatuses(t *testing.T) {
	t.Parallel()

	// A 500 must not be mistaken for any of the statuses the resources act on:
	// IsNotFound in particular drives "silently drop the resource from state",
	// so a helper that matched too broadly would delete managed resources on a
	// transient server error.
	serverError := &APIError{StatusCode: http.StatusInternalServerError}
	if IsNotFound(serverError) || IsConflict(serverError) || IsUnauthorized(serverError) {
		t.Fatal("a 500 was classified as 404/409/401 by at least one helper")
	}
	if IsNotFound(io.EOF) || IsConflict(io.EOF) || IsUnauthorized(io.EOF) {
		t.Fatal("a non-APIError was classified by at least one helper")
	}
}

func TestCreateOrganizationSendsTheDocumentedPayload(t *testing.T) {
	t.Parallel()

	var body map[string]any
	var method, path string
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = io.WriteString(w, `{"id":"org1","name":"Fernhollow (Demo)","country":"US","is_brand":true}`)
	}))

	organization, err := c.CreateOrganization(context.Background(), OrganizationCreate{
		Name: "Fernhollow (Demo)", Country: "US", IsBrand: true,
	})
	if err != nil {
		t.Fatalf("CreateOrganization() returned an unexpected error: %v", err)
	}

	if method != http.MethodPost || path != "/account/api/v1/organizations" {
		t.Fatalf("request = %s %s, want POST /account/api/v1/organizations", method, path)
	}
	if body["name"] != "Fernhollow (Demo)" || body["country"] != "US" || body["is_brand"] != true {
		t.Fatalf("request body = %v, want the create fields verbatim", body)
	}
	if organization.ID != "org1" {
		t.Fatalf("ID = %q, want org1", organization.ID)
	}
}

func TestUpdateOrganizationOmitsUnsetFields(t *testing.T) {
	t.Parallel()

	// The API treats an absent field as "leave unchanged". A payload that
	// serialised nil pointers as nulls or zero values would silently blank
	// name/country on every metadata-only update.
	var raw map[string]json.RawMessage
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&raw)
		_, _ = io.WriteString(w, `{"id":"org1","name":"Fernhollow (Demo)","country":"US","is_brand":false}`)
	}))

	metadata := map[string]string{"team": "catalog"}
	if _, err := c.UpdateOrganization(context.Background(), "org1", OrganizationUpdate{Metadata: &metadata}); err != nil {
		t.Fatalf("UpdateOrganization() returned an unexpected error: %v", err)
	}

	if _, present := raw["name"]; present {
		t.Error("request body carried `name` even though it was not set")
	}
	if _, present := raw["country"]; present {
		t.Error("request body carried `country` even though it was not set")
	}
	if _, present := raw["metadata"]; !present {
		t.Error("request body omitted `metadata`, which was set")
	}
}

func TestFindOrganizationByNameWalksEveryPage(t *testing.T) {
	t.Parallel()

	// The organizations list endpoint has no name filter, so the match is
	// client-side — and a scan that stopped after page 1 would report "no such
	// organization" for anything past the first 100.
	var pagesServed []string
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		pagesServed = append(pagesServed, page)
		switch page {
		case "1":
			_, _ = io.WriteString(w, `{"data":[{"id":"a","name":"Alpha","country":"US","is_brand":false}],
				"pagination":{"page":1,"page_size":100,"total_count":2,"total_pages":2,"has_next":true,"has_previous":false}}`)
		default:
			_, _ = io.WriteString(w, `{"data":[{"id":"b","name":"Beta Foods","country":"CA","is_brand":true}],
				"pagination":{"page":2,"page_size":100,"total_count":2,"total_pages":2,"has_next":false,"has_previous":true}}`)
		}
	}))

	organization, err := c.FindOrganizationByName(context.Background(), "beta foods")
	if err != nil {
		t.Fatalf("FindOrganizationByName() returned an unexpected error: %v", err)
	}
	if organization.ID != "b" {
		t.Fatalf("ID = %q, want b (the match on page 2)", organization.ID)
	}
	if len(pagesServed) != 2 {
		t.Fatalf("served pages = %v, want both pages requested", pagesServed)
	}
}

func TestFindOrganizationByNameReportsAMissAsNotFound(t *testing.T) {
	t.Parallel()

	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[],"pagination":{"page":1,"page_size":100,"total_count":0,"total_pages":0,"has_next":false,"has_previous":false}}`)
	}))

	_, err := c.FindOrganizationByName(context.Background(), "Nope")
	if err == nil {
		t.Fatal("expected an error for a name with no match, got nil")
	}
	if !IsNotFound(err) {
		t.Fatalf("error = %v, want one that IsNotFound recognises", err)
	}
}

func TestFindBrandByNameRequiresAnExactMatch(t *testing.T) {
	t.Parallel()

	// The list endpoint's `name` filter is a *substring* match, so searching
	// for "Oat" happily returns "Oatly" and "Oat Milk Co". Taking the first
	// row would link a product to the wrong brand.
	var detailRequested string
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/brands/api/v1/brands/") {
			detailRequested = strings.TrimPrefix(r.URL.Path, "/brands/api/v1/brands/")
			_, _ = io.WriteString(w, `{"id":"exact","name":"Oat","website":"","description":"",
				"logo_url":null,"has_social_links":false,"created":"2026-01-01T00:00:00Z",
				"instagram":"","facebook":"","twitter":"","linkedin":"","youtube":"","tiktok":"","pinterest":"","threads":""}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[
			{"id":"oatly","name":"Oatly","has_social_links":false,"created":"2026-01-01T00:00:00Z"},
			{"id":"exact","name":"Oat","has_social_links":false,"created":"2026-01-01T00:00:00Z"},
			{"id":"oatmilkco","name":"Oat Milk Co","has_social_links":false,"created":"2026-01-01T00:00:00Z"}
		],"pagination":{"page":1,"page_size":100,"total_count":3,"total_pages":1,"has_next":false,"has_previous":false}}`)
	}))

	brand, err := c.FindBrandByName(context.Background(), "org1", "Oat")
	if err != nil {
		t.Fatalf("FindBrandByName() returned an unexpected error: %v", err)
	}
	if brand.ID != "exact" {
		t.Fatalf("ID = %q, want exact — the substring matches must not win", brand.ID)
	}
	if detailRequested != "exact" {
		t.Fatalf("detail re-read for %q, want the matched brand (the list row omits social links)", detailRequested)
	}
}

func TestFindBrandByNamePassesTheOrganizationFilter(t *testing.T) {
	t.Parallel()

	var query string
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/brands/api/v1/brands/") {
			_, _ = io.WriteString(w, `{"id":"b1","name":"Fernhollow (Demo)","has_social_links":false,"created":"2026-01-01T00:00:00Z"}`)
			return
		}
		query = r.URL.RawQuery
		_, _ = io.WriteString(w, `{"data":[{"id":"b1","name":"Fernhollow (Demo)","has_social_links":false,"created":"2026-01-01T00:00:00Z"}],
			"pagination":{"page":1,"page_size":100,"total_count":1,"total_pages":1,"has_next":false,"has_previous":false}}`)
	}))

	if _, err := c.FindBrandByName(context.Background(), "org1", "Fernhollow (Demo)"); err != nil {
		t.Fatalf("FindBrandByName() returned an unexpected error: %v", err)
	}
	if !strings.Contains(query, "organization_id=org1") {
		t.Fatalf("query = %q, want it to carry organization_id=org1", query)
	}
}

func TestFindBrandByNameOmitsTheOrganizationFilterWhenUnset(t *testing.T) {
	t.Parallel()

	var query string
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/brands/api/v1/brands/") {
			_, _ = io.WriteString(w, `{"id":"b1","name":"Fernhollow (Demo)","has_social_links":false,"created":"2026-01-01T00:00:00Z"}`)
			return
		}
		query = r.URL.RawQuery
		_, _ = io.WriteString(w, `{"data":[{"id":"b1","name":"Fernhollow (Demo)","has_social_links":false,"created":"2026-01-01T00:00:00Z"}],
			"pagination":{"page":1,"page_size":100,"total_count":1,"total_pages":1,"has_next":false,"has_previous":false}}`)
	}))

	if _, err := c.FindBrandByName(context.Background(), "", "Fernhollow (Demo)"); err != nil {
		t.Fatalf("FindBrandByName() returned an unexpected error: %v", err)
	}
	if strings.Contains(query, "organization_id") {
		t.Fatalf("query = %q, want no organization_id when none was supplied", query)
	}
}

func TestDeleteProductSendsTheClaimBodyOnlyWhenScoped(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		organizationID *string
		wantBody       bool
	}{
		"scoped":   {organizationID: stringPointerForTest("org1"), wantBody: true},
		"unscoped": {organizationID: nil, wantBody: false},
		"empty":    {organizationID: stringPointerForTest(""), wantBody: false},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var payload []byte
			c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				payload, _ = io.ReadAll(r.Body)
				w.WriteHeader(http.StatusOK)
			}))

			if err := c.DeleteProduct(context.Background(), "09520000123451", test.organizationID); err != nil {
				t.Fatalf("DeleteProduct() returned an unexpected error: %v", err)
			}
			if got := len(payload) > 0; got != test.wantBody {
				t.Fatalf("body sent = %v (%q), want %v", got, payload, test.wantBody)
			}
		})
	}
}

func TestGetProductEscapesThePathSegment(t *testing.T) {
	t.Parallel()

	// A GTIN arrives from user config. Interpolating it raw would let a value
	// like "1/../../admin" walk to another endpoint.
	var seenPath string
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.EscapedPath()
		_, _ = io.WriteString(w, `{"id":"p","gtin":"00000000000000","product_name":"","is_claimed":false,
			"data_source":"crowd_sourced","confidence_score":0,"field_confidence":{},"date_label_compliance":{}}`)
	}))

	if _, err := c.GetProduct(context.Background(), "a b/c"); err != nil {
		t.Fatalf("GetProduct() returned an unexpected error: %v", err)
	}
	if strings.Contains(seenPath, "/a b/c") {
		t.Fatalf("path = %q, want the GTIN percent-encoded rather than expanded into path segments", seenPath)
	}
}

func TestContextCancellationPropagates(t *testing.T) {
	t.Parallel()

	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{}`)
	}))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := c.GetOrganization(ctx, "org"); err == nil {
		t.Fatal("expected the cancelled context to surface as an error, got nil")
	}
}

func stringPointerForTest(value string) *string { return &value }
