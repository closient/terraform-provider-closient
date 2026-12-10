package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// ResolutionRule mirrors the `ResolutionRuleOut` schema of the Resolver API.
type ResolutionRule struct {
	ID              string            `json:"id"`
	OrganizationID  *string           `json:"organization_id"`
	ScopeType       string            `json:"scope_type"`
	ScopeID         *string           `json:"scope_id"`
	OrderIndex      int64             `json:"order_index"`
	Enabled         bool              `json:"enabled"`
	AbsoluteStartAt *string           `json:"absolute_start_at"`
	AbsoluteEndAt   *string           `json:"absolute_end_at"`
	AnnualStartMMDD *string           `json:"annual_start_mmdd"`
	AnnualEndMMDD   *string           `json:"annual_end_mmdd"`
	DaysOfWeek      []int64           `json:"days_of_week"`
	TimeOfDayStart  *string           `json:"time_of_day_start"`
	TimeOfDayEnd    *string           `json:"time_of_day_end"`
	Timezone        *string           `json:"timezone"`
	LinkType        *string           `json:"link_type"`
	LocationCountry []string          `json:"location_countries"`
	LocationRegions []string          `json:"location_regions"`
	LocationCities  []string          `json:"location_cities"`
	DestinationType string            `json:"destination_type"`
	CustomURL       *string           `json:"custom_url"`
	OnCustomURLDead string            `json:"on_custom_url_dead"`
	SectionAnchor   *string           `json:"section_anchor"`
	Metadata        map[string]string `json:"metadata"`
	Created         string            `json:"created"`
	Modified        string            `json:"modified"`
}

// ResolutionRuleInput is the request body for both create (POST) and update
// (PUT).
//
// PUT applies only the keys present in the body (`exclude_unset`) and treats an
// explicit null as "clear this field". Every nullable field is therefore sent
// every time, with no `omitempty`: a nil pointer or slice serialises to null,
// which is exactly how a criterion removed from configuration gets cleared on
// the server. Omitting it instead would leave the old value in force forever.
type ResolutionRuleInput struct {
	ScopeType       string            `json:"scope_type"`
	ScopeID         *string           `json:"scope_id"`
	OrderIndex      int64             `json:"order_index"`
	Enabled         bool              `json:"enabled"`
	AbsoluteStartAt *string           `json:"absolute_start_at"`
	AbsoluteEndAt   *string           `json:"absolute_end_at"`
	AnnualStartMMDD *string           `json:"annual_start_mmdd"`
	AnnualEndMMDD   *string           `json:"annual_end_mmdd"`
	DaysOfWeek      []int64           `json:"days_of_week"`
	TimeOfDayStart  *string           `json:"time_of_day_start"`
	TimeOfDayEnd    *string           `json:"time_of_day_end"`
	Timezone        *string           `json:"timezone"`
	LinkType        *string           `json:"link_type"`
	LocationCountry []string          `json:"location_countries"`
	LocationRegions []string          `json:"location_regions"`
	LocationCities  []string          `json:"location_cities"`
	DestinationType string            `json:"destination_type"`
	CustomURL       *string           `json:"custom_url"`
	OnCustomURLDead string            `json:"on_custom_url_dead"`
	SectionAnchor   *string           `json:"section_anchor"`
	Metadata        map[string]string `json:"metadata"`
}

const resolutionRulesPath = "/resolver/api/v1/resolution-rules"

func resolutionRulePath(ruleID string) string {
	return fmt.Sprintf("/resolver/api/v1/resolution-rules/%s", url.PathEscape(ruleID))
}

// CreateResolutionRule POSTs /resolver/api/v1/resolution-rules. The path carries no
// organization; naming it in the query lands the rule in that one, and a
// key that does not belong to it gets a 404 rather than a rule somewhere else.
func (c *Client) CreateResolutionRule(ctx context.Context, organizationID string, payload ResolutionRuleInput) (*ResolutionRule, error) {
	var out ResolutionRule
	query := url.Values{"organization_id": {organizationID}}
	if err := c.do(ctx, http.MethodPost, resolutionRulesPath, query, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetResolutionRule GETs /resolver/api/v1/resolution-rules/{rule_id}.
func (c *Client) GetResolutionRule(ctx context.Context, ruleID string) (*ResolutionRule, error) {
	var out ResolutionRule
	if err := c.do(ctx, http.MethodGet, resolutionRulePath(ruleID), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateResolutionRule PUTs /resolver/api/v1/resolution-rules/{rule_id}.
func (c *Client) UpdateResolutionRule(ctx context.Context, ruleID string, payload ResolutionRuleInput) (*ResolutionRule, error) {
	var out ResolutionRule
	if err := c.do(ctx, http.MethodPut, resolutionRulePath(ruleID), nil, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteResolutionRule DELETEs /resolver/api/v1/resolution-rules/{rule_id}.
func (c *Client) DeleteResolutionRule(ctx context.Context, ruleID string) error {
	return c.do(ctx, http.MethodDelete, resolutionRulePath(ruleID), nil, nil, nil)
}
