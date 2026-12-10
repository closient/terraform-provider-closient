package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Brand mirrors the `BrandDetailOut` schema of the Brands API.
//
// Note the absence of an `organization_id` field: the API does not return the
// owning organization on a brand read. That is why closient_brand is imported
// with a composite `<organization_id>/<brand_id>` ID — see the resource's
// ImportState and docs/resources/brand.md.
type Brand struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Website        string            `json:"website"`
	Description    string            `json:"description"`
	LogoURL        *string           `json:"logo_url"`
	HasSocialLinks bool              `json:"has_social_links"`
	Created        string            `json:"created"`
	Instagram      string            `json:"instagram"`
	Facebook       string            `json:"facebook"`
	Twitter        string            `json:"twitter"`
	LinkedIn       string            `json:"linkedin"`
	YouTube        string            `json:"youtube"`
	TikTok         string            `json:"tiktok"`
	Pinterest      string            `json:"pinterest"`
	Threads        string            `json:"threads"`
	Metadata       map[string]string `json:"metadata,omitempty"`
}

// BrandCreate mirrors the `BrandCreateIn` request schema.
type BrandCreate struct {
	OrganizationID string             `json:"organization_id"`
	Name           string             `json:"name"`
	Website        string             `json:"website,omitempty"`
	Description    string             `json:"description,omitempty"`
	Metadata       *map[string]string `json:"metadata,omitempty"`
}

// BrandUpdate mirrors the `BrandUpdateIn` request schema. Pointers again
// because null means "leave unchanged" on this endpoint.
type BrandUpdate struct {
	Name        *string            `json:"name,omitempty"`
	Website     *string            `json:"website,omitempty"`
	Description *string            `json:"description,omitempty"`
	Instagram   *string            `json:"instagram,omitempty"`
	Facebook    *string            `json:"facebook,omitempty"`
	Twitter     *string            `json:"twitter,omitempty"`
	LinkedIn    *string            `json:"linkedin,omitempty"`
	YouTube     *string            `json:"youtube,omitempty"`
	TikTok      *string            `json:"tiktok,omitempty"`
	Pinterest   *string            `json:"pinterest,omitempty"`
	Threads     *string            `json:"threads,omitempty"`
	Metadata    *map[string]string `json:"metadata,omitempty"`
}

type pagedBrands struct {
	Data       []Brand        `json:"data"`
	Pagination PaginationMeta `json:"pagination"`
}

// CreateBrand POSTs /brands/api/v1/brands.
func (c *Client) CreateBrand(ctx context.Context, payload BrandCreate) (*Brand, error) {
	var out Brand
	if err := c.do(ctx, http.MethodPost, "/brands/api/v1/brands", nil, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetBrand GETs /brands/api/v1/brands/{id}.
func (c *Client) GetBrand(ctx context.Context, id string) (*Brand, error) {
	var out Brand
	path := fmt.Sprintf("/brands/api/v1/brands/%s", url.PathEscape(id))
	if err := c.do(ctx, http.MethodGet, path, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateBrand PATCHes /brands/api/v1/brands/{id}.
func (c *Client) UpdateBrand(ctx context.Context, id string, payload BrandUpdate) (*Brand, error) {
	var out Brand
	path := fmt.Sprintf("/brands/api/v1/brands/%s", url.PathEscape(id))
	if err := c.do(ctx, http.MethodPatch, path, nil, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteBrand DELETEs /brands/api/v1/brands/{id}.
func (c *Client) DeleteBrand(ctx context.Context, id string) error {
	path := fmt.Sprintf("/brands/api/v1/brands/%s", url.PathEscape(id))
	return c.do(ctx, http.MethodDelete, path, nil, nil, nil)
}

// FindBrandByName resolves a brand by exact (case-insensitive) name within one
// organization, using the list endpoint's server-side `name` and
// `organization_id` filters.
//
// The `name` filter is a substring match, so the exact comparison is redone
// client-side rather than trusting the first row back.
func (c *Client) FindBrandByName(ctx context.Context, organizationID, name string) (*Brand, error) {
	wanted := strings.ToLower(strings.TrimSpace(name))

	for page := 1; ; page++ {
		query := url.Values{}
		query.Set("name", name)
		query.Set("page", strconv.Itoa(page))
		query.Set("page_size", strconv.Itoa(maxPageSize))
		if organizationID != "" {
			query.Set("organization_id", organizationID)
		}

		var out pagedBrands
		if err := c.do(ctx, http.MethodGet, "/brands/api/v1/brands", query, nil, &out); err != nil {
			return nil, err
		}
		for index := range out.Data {
			if strings.ToLower(out.Data[index].Name) == wanted {
				// The list endpoint returns BrandOut, which omits the social
				// links present on BrandDetailOut. Re-read the detail so the
				// data source populates every documented attribute.
				return c.GetBrand(ctx, out.Data[index].ID)
			}
		}
		if !out.Pagination.HasNext {
			return nil, &APIError{
				Method:     http.MethodGet,
				Path:       "/brands/api/v1/brands",
				StatusCode: http.StatusNotFound,
				Message:    fmt.Sprintf("no brand named %q was found", name),
			}
		}
	}
}
