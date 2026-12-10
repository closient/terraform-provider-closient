package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// Product mirrors the `ProductOut` schema of the Products API.
//
// Only the fields the provider manages or exposes are modelled. ProductOut
// also carries derived read-only analysis (confidence scores, dietary
// sensitivities, AB 660 date-label compliance) that is recomputed on every
// read and would produce permanent plan diffs if surfaced as attributes, so it
// is deliberately left out of the Terraform schema.
type Product struct {
	ID           string `json:"id"`
	GTIN         string `json:"gtin"`
	ProductName  string `json:"product_name"`
	Brand        string `json:"brand"`
	Manufacturer string `json:"manufacturer"`
	Description  string `json:"description"`
	ImageURL     string `json:"image_url"`

	CountryOfOrigin string `json:"country_of_origin"`
	NetContent      string `json:"net_content"`

	IsClaimed bool    `json:"is_claimed"`
	OwnerID   *string `json:"owner_id"`

	GPCSegmentCode string `json:"gpc_segment_code"`
	GPCFamilyCode  string `json:"gpc_family_code"`
	GPCClassCode   string `json:"gpc_class_code"`
	GPCBrickCode   string `json:"gpc_brick_code"`

	DataSource      string  `json:"data_source"`
	ConfidenceScore float64 `json:"confidence_score"`

	Metadata map[string]string `json:"metadata,omitempty"`
}

// ProductCreate mirrors the `ProductCreatePayload` request schema.
type ProductCreate struct {
	GTIN            string             `json:"gtin"`
	OrganizationID  *string            `json:"organization_id,omitempty"`
	ProductName     string             `json:"product_name,omitempty"`
	Description     string             `json:"description,omitempty"`
	CountryOfOrigin string             `json:"country_of_origin,omitempty"`
	NetContent      string             `json:"net_content,omitempty"`
	Ingredients     *string            `json:"ingredients,omitempty"`
	Metadata        *map[string]string `json:"metadata,omitempty"`
}

// ProductUpdate mirrors the `ProductPatchPayload` request schema. Only
// explicitly provided (non-null) fields are updated by the API, so every field
// is a pointer.
type ProductUpdate struct {
	ProductName         *string            `json:"product_name,omitempty"`
	Brand               *string            `json:"brand,omitempty"`
	Description         *string            `json:"description,omitempty"`
	Manufacturer        *string            `json:"manufacturer,omitempty"`
	CountryOfOrigin     *string            `json:"country_of_origin,omitempty"`
	NetContent          *string            `json:"net_content,omitempty"`
	UsageInstructions   *string            `json:"usage_instructions,omitempty"`
	BrandProductPageURL *string            `json:"brand_product_page_url,omitempty"`
	PrimaryLanguage     *string            `json:"primary_language,omitempty"`
	Ingredients         *string            `json:"ingredients,omitempty"`
	GPCSegmentCode      *string            `json:"gpc_segment_code,omitempty"`
	GPCFamilyCode       *string            `json:"gpc_family_code,omitempty"`
	GPCClassCode        *string            `json:"gpc_class_code,omitempty"`
	GPCBrickCode        *string            `json:"gpc_brick_code,omitempty"`
	Metadata            *map[string]string `json:"metadata,omitempty"`
}

// ProductClaim mirrors the `ClaimPayload` request schema, used as the optional
// body of the delete/unclaim call.
type ProductClaim struct {
	OrganizationID *string `json:"organization_id,omitempty"`
}

// CreateProduct POSTs /products/api/v1/products.
func (c *Client) CreateProduct(ctx context.Context, payload ProductCreate) (*Product, error) {
	var out Product
	if err := c.do(ctx, http.MethodPost, "/products/api/v1/products", nil, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetProduct GETs /products/api/v1/products/{gtin}.
func (c *Client) GetProduct(ctx context.Context, gtin string) (*Product, error) {
	var out Product
	path := fmt.Sprintf("/products/api/v1/products/%s", url.PathEscape(gtin))
	if err := c.do(ctx, http.MethodGet, path, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateProduct PATCHes /products/api/v1/products/{gtin}.
func (c *Client) UpdateProduct(ctx context.Context, gtin string, payload ProductUpdate) (*Product, error) {
	var out Product
	path := fmt.Sprintf("/products/api/v1/products/%s", url.PathEscape(gtin))
	if err := c.do(ctx, http.MethodPatch, path, nil, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteProduct DELETEs /products/api/v1/products/{gtin}.
//
// IMPORTANT: this is an *unclaim*, not a row deletion. The Closient catalog is
// shared and crowd-sourced — a GTIN record survives the call. What the
// endpoint does (per apps/products/api/products.py: "Unclaim and deactivate a
// product GTIN. Sets brand to null and disables resolver.") is release the
// organization's ownership claim. The provider documents this on the resource
// so nobody reads `terraform destroy` as "the GTIN is gone".
func (c *Client) DeleteProduct(ctx context.Context, gtin string, organizationID *string) error {
	path := fmt.Sprintf("/products/api/v1/products/%s", url.PathEscape(gtin))
	var body any
	if organizationID != nil && *organizationID != "" {
		body = ProductClaim{OrganizationID: organizationID}
	}
	return c.do(ctx, http.MethodDelete, path, nil, body, nil)
}

// ClaimProduct POSTs /products/api/v1/products/{gtin}/claim.
//
// Used when a GTIN already exists in the shared catalog (created by a scan or
// an open-data import) and Terraform is asked to manage it: creating it again
// would 4xx, so the resource claims the existing row instead.
func (c *Client) ClaimProduct(ctx context.Context, gtin string, organizationID *string) (*Product, error) {
	path := fmt.Sprintf("/products/api/v1/products/%s/claim", url.PathEscape(gtin))
	var body any
	if organizationID != nil && *organizationID != "" {
		body = ProductClaim{OrganizationID: organizationID}
	}
	var out Product
	if err := c.do(ctx, http.MethodPost, path, nil, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
