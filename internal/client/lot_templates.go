package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// LotTemplate mirrors the `LotTemplateOut` schema of the Products API.
//
// Lot templates are scoped to the organization behind the API key; no
// organization appears in any path.
type LotTemplate struct {
	ID                  string  `json:"id"`
	Name                string  `json:"name"`
	Description         string  `json:"description"`
	TargetField         string  `json:"target_field"`
	FormatString        string  `json:"format_string"`
	CharacterSet        string  `json:"character_set"`
	CheckDigitAlgorithm string  `json:"check_digit_algorithm"`
	ResetCondition      string  `json:"reset_condition"`
	ResetThreshold      *int64  `json:"reset_threshold"`
	ScopeKind           string  `json:"scope_kind"`
	StartingValue       int64   `json:"starting_value"`
	MaxCollisionRetries int64   `json:"max_collision_retries"`
	Version             int64   `json:"version"`
	ParentTemplateID    *string `json:"parent_template_id"`
	IsArchived          bool    `json:"is_archived"`
	Created             string  `json:"created"`
	Modified            string  `json:"modified"`
}

// LotTemplateCreate mirrors `LotTemplateCreateIn`.
type LotTemplateCreate struct {
	Name                string `json:"name"`
	FormatString        string `json:"format_string"`
	TargetField         string `json:"target_field,omitempty"`
	Description         string `json:"description,omitempty"`
	CharacterSet        string `json:"character_set,omitempty"`
	CheckDigitAlgorithm string `json:"check_digit_algorithm,omitempty"`
	ResetCondition      string `json:"reset_condition,omitempty"`
	ResetThreshold      *int64 `json:"reset_threshold,omitempty"`
	ScopeKind           string `json:"scope_kind,omitempty"`
	StartingValue       *int64 `json:"starting_value,omitempty"`
	MaxCollisionRetries *int64 `json:"max_collision_retries,omitempty"`
}

// LotTemplatePatch mirrors `LotTemplatePatchIn`. The endpoint drops null
// fields (`if v is not None`), so a nil pointer means "leave unchanged" and
// there is no way to null a field out — callers clear text with "".
type LotTemplatePatch struct {
	Name                *string `json:"name,omitempty"`
	FormatString        *string `json:"format_string,omitempty"`
	Description         *string `json:"description,omitempty"`
	CharacterSet        *string `json:"character_set,omitempty"`
	CheckDigitAlgorithm *string `json:"check_digit_algorithm,omitempty"`
	ResetCondition      *string `json:"reset_condition,omitempty"`
	ResetThreshold      *int64  `json:"reset_threshold,omitempty"`
	ScopeKind           *string `json:"scope_kind,omitempty"`
	StartingValue       *int64  `json:"starting_value,omitempty"`
	MaxCollisionRetries *int64  `json:"max_collision_retries,omitempty"`
}

const lotTemplatesPath = "/products/api/v1/lots/templates/"

func lotTemplatePath(id string) string {
	return fmt.Sprintf("%s%s/", lotTemplatesPath, url.PathEscape(id))
}

// CreateLotTemplate POSTs /products/api/v1/lots/templates/.
func (c *Client) CreateLotTemplate(ctx context.Context, payload LotTemplateCreate) (*LotTemplate, error) {
	var out LotTemplate
	if err := c.do(ctx, http.MethodPost, lotTemplatesPath, nil, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetLotTemplate GETs /products/api/v1/lots/templates/{id}/. Archived
// templates are still returned, with is_archived set.
func (c *Client) GetLotTemplate(ctx context.Context, id string) (*LotTemplate, error) {
	var out LotTemplate
	if err := c.do(ctx, http.MethodGet, lotTemplatePath(id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateLotTemplate PATCHes /products/api/v1/lots/templates/{id}/.
func (c *Client) UpdateLotTemplate(ctx context.Context, id string, payload LotTemplatePatch) (*LotTemplate, error) {
	var out LotTemplate
	if err := c.do(ctx, http.MethodPatch, lotTemplatePath(id), nil, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ArchiveLotTemplate POSTs /products/api/v1/lots/templates/{id}/archive/.
// The API has no DELETE and no unarchive route.
func (c *Client) ArchiveLotTemplate(ctx context.Context, id string) (*LotTemplate, error) {
	var out LotTemplate
	path := lotTemplatePath(id) + "archive/"
	if err := c.do(ctx, http.MethodPost, path, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
