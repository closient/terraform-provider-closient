package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Organization mirrors the `OrganizationOut` schema of the Account API.
type Organization struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Country  string            `json:"country"`
	IsBrand  bool              `json:"is_brand"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// OrganizationCreate mirrors the `OrganizationCreate` request schema.
type OrganizationCreate struct {
	Name    string `json:"name"`
	Country string `json:"country"`
	IsBrand bool   `json:"is_brand"`
}

// OrganizationUpdate mirrors the `OrganizationUpdate` request schema. Every
// field is a pointer because the endpoint treats null as "leave unchanged" —
// sending a zero value would silently blank the field.
type OrganizationUpdate struct {
	Name     *string            `json:"name,omitempty"`
	Country  *string            `json:"country,omitempty"`
	IsBrand  *bool              `json:"is_brand,omitempty"`
	Metadata *map[string]string `json:"metadata,omitempty"`
}

type pagedOrganizations struct {
	Data       []Organization `json:"data"`
	Pagination PaginationMeta `json:"pagination"`
}

// OrganizationCreated mirrors `OrganizationCreatedOut`: the organization plus
// its founding manager-role API key, which the API returns to every API-key
// caller and never shows again.
type OrganizationCreated struct {
	Organization
	APIKey string `json:"api_key,omitempty"`
}

// CreateOrganization POSTs /account/api/v1/organizations.
func (c *Client) CreateOrganization(ctx context.Context, payload OrganizationCreate) (*OrganizationCreated, error) {
	var out OrganizationCreated
	if err := c.do(ctx, http.MethodPost, "/account/api/v1/organizations", nil, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetOrganization GETs /account/api/v1/organizations/{id}.
func (c *Client) GetOrganization(ctx context.Context, id string) (*Organization, error) {
	var out Organization
	path := fmt.Sprintf("/account/api/v1/organizations/%s", url.PathEscape(id))
	if err := c.do(ctx, http.MethodGet, path, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateOrganization PUTs /account/api/v1/organizations/{id}.
func (c *Client) UpdateOrganization(ctx context.Context, id string, payload OrganizationUpdate) (*Organization, error) {
	var out Organization
	path := fmt.Sprintf("/account/api/v1/organizations/%s", url.PathEscape(id))
	if err := c.do(ctx, http.MethodPut, path, nil, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteOrganization DELETEs /account/api/v1/organizations/{id}.
func (c *Client) DeleteOrganization(ctx context.Context, id string) error {
	path := fmt.Sprintf("/account/api/v1/organizations/%s", url.PathEscape(id))
	return c.do(ctx, http.MethodDelete, path, nil, nil, nil)
}

// FindOrganizationByName walks the caller's organizations and returns the one
// whose name matches case-insensitively.
//
// The list endpoint has no `name` filter (unlike brands), so this is a
// client-side scan. It is bounded: the list only ever contains organizations
// the calling key is a member of, which is a handful, not a catalog.
func (c *Client) FindOrganizationByName(ctx context.Context, name string) (*Organization, error) {
	wanted := strings.ToLower(strings.TrimSpace(name))

	for page := 1; ; page++ {
		query := url.Values{}
		query.Set("page", strconv.Itoa(page))
		query.Set("page_size", strconv.Itoa(maxPageSize))

		var out pagedOrganizations
		if err := c.do(ctx, http.MethodGet, "/account/api/v1/organizations", query, nil, &out); err != nil {
			return nil, err
		}
		for index := range out.Data {
			if strings.ToLower(out.Data[index].Name) == wanted {
				return &out.Data[index], nil
			}
		}
		if !out.Pagination.HasNext {
			return nil, &APIError{
				Method:     http.MethodGet,
				Path:       "/account/api/v1/organizations",
				StatusCode: http.StatusNotFound,
				Message:    fmt.Sprintf("no organization named %q is visible to this API key", name),
			}
		}
	}
}
