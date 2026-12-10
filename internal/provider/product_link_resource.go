package provider

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/closient/terraform-provider-closient/internal/client"
)

var (
	_ resource.Resource                = (*productLinkResource)(nil)
	_ resource.ResourceWithConfigure   = (*productLinkResource)(nil)
	_ resource.ResourceWithImportState = (*productLinkResource)(nil)
)

// NewProductLinkResource registers `closient_product_link`.
func NewProductLinkResource() resource.Resource { return &productLinkResource{} }

type productLinkResource struct {
	client *client.Client
}

type productLinkModel struct {
	ID              types.String `tfsdk:"id"`
	OrganizationID  types.String `tfsdk:"organization_id"`
	ScopeType       types.String `tfsdk:"scope_type"`
	ScopeID         types.String `tfsdk:"scope_id"`
	OrderIndex      types.Int64  `tfsdk:"order_index"`
	Enabled         types.Bool   `tfsdk:"enabled"`
	AbsoluteStartAt types.String `tfsdk:"absolute_start_at"`
	AbsoluteEndAt   types.String `tfsdk:"absolute_end_at"`
	AnnualStartMMDD types.String `tfsdk:"annual_start_mmdd"`
	AnnualEndMMDD   types.String `tfsdk:"annual_end_mmdd"`
	DaysOfWeek      types.Set    `tfsdk:"days_of_week"`
	TimeOfDayStart  types.String `tfsdk:"time_of_day_start"`
	TimeOfDayEnd    types.String `tfsdk:"time_of_day_end"`
	Timezone        types.String `tfsdk:"timezone"`
	LinkType        types.String `tfsdk:"link_type"`
	LocationCountry types.Set    `tfsdk:"location_countries"`
	LocationRegions types.Set    `tfsdk:"location_regions"`
	LocationCities  types.Set    `tfsdk:"location_cities"`
	DestinationType types.String `tfsdk:"destination_type"`
	CustomURL       types.String `tfsdk:"custom_url"`
	OnCustomURLDead types.String `tfsdk:"on_custom_url_dead"`
	SectionAnchor   types.String `tfsdk:"section_anchor"`
	Metadata        types.Map    `tfsdk:"metadata"`
	Created         types.String `tfsdk:"created"`
	Modified        types.String `tfsdk:"modified"`
}

func (r *productLinkResource) Metadata(_ context.Context, request resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_product_link"
}

var mmddPattern = regexp.MustCompile(`^(0[1-9]|1[0-2])-(0[1-9]|[12]\d|3[01])$`)

func (r *productLinkResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	response.Schema = schema.Schema{
		MarkdownDescription: "A resolution rule: where a scan of a GS1 Digital Link is sent, and under what " +
			"conditions. Rules attach to an organization, brand, product, batch or serial, and the resolver " +
			"walks scopes most-specific first.\n\n" +
			"## Ordering\n\n" +
			"Rules in the same bucket (the same `scope_type` and `scope_id`) are evaluated in ascending " +
			"`order_index`, and **the first rule that matches wins**. `order_index` is an ordinary, required " +
			"attribute of each rule — there is no separate ordering resource — and the server enforces that it " +
			"is unique within the bucket.\n\n" +
			"That uniqueness is what keeps this safe: two rules configured with the same index fail loudly on " +
			"apply rather than interleaving into an order nobody wrote. It also means a swap cannot be applied " +
			"in one step, because moving rule A onto B's index collides with B until B has moved. Two habits " +
			"avoid it: leave gaps (`10`, `20`, `30`) so a rule can be inserted or moved to a free index, and, " +
			"when exchanging two rules, apply once with one of them on a temporary index first.\n\n" +
			"~> The resource is called `closient_product_link` but covers every scope, not only products.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "URL-safe 22-character rule identifier.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"organization_id": schema.StringAttribute{
				MarkdownDescription: "Identifier of the organization that owns the rule. Changing it forces a new rule.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"scope_type": schema.StringAttribute{
				MarkdownDescription: "Level the rule applies at: `ORGANIZATION`, `BRAND`, `PRODUCT`, `BATCH` or " +
					"`SERIAL`. Changing it forces a new rule.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.OneOf("ORGANIZATION", "BRAND", "PRODUCT", "BATCH", "SERIAL")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"scope_id": schema.StringAttribute{
				MarkdownDescription: "The scoped entity: the brand, product, batch or serial the rule is for. " +
					"Required unless `scope_type` is `ORGANIZATION`. The API accepts the 22-character short ID or " +
					"the canonical UUID and always answers with the short ID; the value written in configuration " +
					"is kept in state as written. For an `ORGANIZATION` rule left unset, the API fills in the " +
					"organization's ID. Changing it forces a new rule.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					scopeIDKeptWhileScopeHolds{},
					stringplanmodifier.RequiresReplace(),
				},
			},
			"order_index": schema.Int64Attribute{
				MarkdownDescription: "Evaluation order within the rule's bucket; lower values are evaluated first " +
					"and the first match wins. Unique per `(scope_type, scope_id)`. See the ordering notes above.",
				Required: true,
			},
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Whether the rule is active. Disabled rules are skipped but kept. Defaults to " +
					"`true`.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
			},
			"absolute_start_at": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 instant from which the rule matches (inclusive).",
				Optional:            true,
			},
			"absolute_end_at": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 instant until which the rule matches (exclusive).",
				Optional:            true,
			},
			"annual_start_mmdd": schema.StringAttribute{
				MarkdownDescription: "Annually recurring start date as `MM-DD`. A start later in the year than the " +
					"end wraps over New Year.",
				Optional:   true,
				Validators: []validator.String{stringvalidator.RegexMatches(mmddPattern, "must be MM-DD, e.g. 11-15")},
			},
			"annual_end_mmdd": schema.StringAttribute{
				MarkdownDescription: "Annually recurring end date as `MM-DD`.",
				Optional:            true,
				Validators:          []validator.String{stringvalidator.RegexMatches(mmddPattern, "must be MM-DD, e.g. 01-05")},
			},
			"days_of_week": schema.SetAttribute{
				MarkdownDescription: "Days the rule may match, `0` (Monday) to `6` (Sunday).",
				Optional:            true,
				ElementType:         types.Int64Type,
				Validators:          []validator.Set{setvalidator.ValueInt64sAre(int64validator.Between(0, 6))},
			},
			"time_of_day_start": schema.StringAttribute{
				MarkdownDescription: "Earliest time of day the rule matches, `HH:MM` (24-hour, inclusive). A start " +
					"later than the end wraps midnight.",
				Optional: true,
			},
			"time_of_day_end": schema.StringAttribute{
				MarkdownDescription: "Time of day the rule stops matching, `HH:MM` (24-hour, exclusive).",
				Optional:            true,
			},
			"timezone": schema.StringAttribute{
				MarkdownDescription: "IANA timezone used to evaluate every time criterion. When unset, the " +
					"organization's timezone applies.",
				Optional: true,
			},
			"link_type": schema.StringAttribute{
				MarkdownDescription: "GS1 link type the rule applies to. When unset, it applies to every link type.",
				Optional:            true,
			},
			"location_countries": schema.SetAttribute{
				MarkdownDescription: "ISO 3166-1 alpha-2 country codes the rule applies to (case-insensitive). " +
					"When unset, any country.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"location_regions": schema.SetAttribute{
				MarkdownDescription: "Region (state or province) names the rule applies to (case-insensitive). " +
					"When unset, any region.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"location_cities": schema.SetAttribute{
				MarkdownDescription: "City names the rule applies to (case-insensitive). When unset, any city.",
				Optional:            true,
				ElementType:         types.StringType,
			},
			"destination_type": schema.StringAttribute{
				MarkdownDescription: "Where the scan goes: `HOSTED_PAGE` for the Closient product page, or " +
					"`CUSTOM_URL` to redirect to `custom_url`.",
				Required:   true,
				Validators: []validator.String{stringvalidator.OneOf("HOSTED_PAGE", "CUSTOM_URL")},
			},
			"custom_url": schema.StringAttribute{
				MarkdownDescription: "Redirect target. Required when `destination_type` is `CUSTOM_URL`. Up to 2048 " +
					"characters.",
				Optional:   true,
				Validators: []validator.String{stringvalidator.LengthAtMost(2048)},
			},
			"on_custom_url_dead": schema.StringAttribute{
				MarkdownDescription: "What happens when the URL-health monitor has marked `custom_url` dead: " +
					"`SKIP_RULE` falls through to the next matching rule, `FALLBACK_TO_HOSTED` sends the scan to " +
					"the Closient-hosted page. Defaults to `SKIP_RULE`.",
				Optional:   true,
				Computed:   true,
				Default:    stringdefault.StaticString("SKIP_RULE"),
				Validators: []validator.String{stringvalidator.OneOf("SKIP_RULE", "FALLBACK_TO_HOSTED")},
			},
			"section_anchor": schema.StringAttribute{
				MarkdownDescription: "Section of the hosted page to scroll to (for example `where-to-buy`). Only " +
					"valid when `destination_type` is `HOSTED_PAGE`.",
				Optional: true,
			},
			"metadata": schema.MapAttribute{
				MarkdownDescription: "Developer-attached key/value data. Up to 50 keys; keys max 40 characters, " +
					"values max 500 characters.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"created": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp of when the rule was created.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"modified": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp of the last modification.",
				Computed:            true,
			},
		},
	}
}

func (r *productLinkResource) Configure(_ context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	r.client = clientFromResourceConfigure(request, response)
}

func (r *productLinkResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var plan productLinkModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	payload := plan.payload(ctx, &response.Diagnostics)
	if response.Diagnostics.HasError() {
		return
	}

	created, err := r.client.CreateResolutionRule(ctx, plan.OrganizationID.ValueString(), payload)
	if err != nil {
		response.Diagnostics.AddError(errorSummary("create the resolution rule", err))
		return
	}

	plan.write(ctx, created, &response.Diagnostics)
	response.Diagnostics.Append(response.State.Set(ctx, &plan)...)
}

func (r *productLinkResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var state productLinkModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	rule, err := r.client.GetResolutionRule(ctx, state.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError(errorSummary("read the resolution rule", err))
		return
	}

	state.write(ctx, rule, &response.Diagnostics)
	response.Diagnostics.Append(response.State.Set(ctx, &state)...)
}

func (r *productLinkResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var plan, state productLinkModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	payload := plan.payload(ctx, &response.Diagnostics)
	if response.Diagnostics.HasError() {
		return
	}

	updated, err := r.client.UpdateResolutionRule(ctx, state.ID.ValueString(), payload)
	if err != nil {
		response.Diagnostics.AddError(errorSummary("update the resolution rule", err))
		return
	}

	plan.ID = state.ID
	plan.write(ctx, updated, &response.Diagnostics)
	response.Diagnostics.Append(response.State.Set(ctx, &plan)...)
}

func (r *productLinkResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var state productLinkModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	if err := r.client.DeleteResolutionRule(ctx, state.ID.ValueString()); err != nil {
		if client.IsNotFound(err) {
			return
		}
		response.Diagnostics.AddError(errorSummary("delete the resolution rule", err))
	}
}

// ImportState accepts the bare rule ID. Unlike a brand, a rule's read
// response names its organization, so nothing needs to be supplied alongside.
func (r *productLinkResource) ImportState(ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse) {
	response.Diagnostics.Append(response.State.SetAttribute(ctx, path.Root("id"), request.ID)...)
}

// payload turns the plan into the request body. Every nullable field is
// always present (null when unset) so that removing a criterion from
// configuration clears it server-side; see client.ResolutionRuleInput.
func (m productLinkModel) payload(ctx context.Context, diagnostics *diag.Diagnostics) client.ResolutionRuleInput {
	return client.ResolutionRuleInput{
		ScopeType:       m.ScopeType.ValueString(),
		ScopeID:         stringPointer(m.ScopeID),
		OrderIndex:      m.OrderIndex.ValueInt64(),
		Enabled:         m.Enabled.ValueBool(),
		AbsoluteStartAt: stringPointer(m.AbsoluteStartAt),
		AbsoluteEndAt:   stringPointer(m.AbsoluteEndAt),
		AnnualStartMMDD: stringPointer(m.AnnualStartMMDD),
		AnnualEndMMDD:   stringPointer(m.AnnualEndMMDD),
		DaysOfWeek:      setToInt64s(ctx, m.DaysOfWeek, diagnostics),
		TimeOfDayStart:  stringPointer(m.TimeOfDayStart),
		TimeOfDayEnd:    stringPointer(m.TimeOfDayEnd),
		Timezone:        stringPointer(m.Timezone),
		LinkType:        stringPointer(m.LinkType),
		LocationCountry: setToStrings(ctx, m.LocationCountry, diagnostics),
		LocationRegions: setToStrings(ctx, m.LocationRegions, diagnostics),
		LocationCities:  setToStrings(ctx, m.LocationCities, diagnostics),
		DestinationType: m.DestinationType.ValueString(),
		CustomURL:       stringPointer(m.CustomURL),
		OnCustomURLDead: m.OnCustomURLDead.ValueString(),
		SectionAnchor:   stringPointer(m.SectionAnchor),
		Metadata:        metadataForRule(ctx, m.Metadata, diagnostics),
	}
}

// metadataForRule is metadataToAPI without the pointer: a null map is sent as
// null, which the rule endpoint documents as "clear".
func metadataForRule(ctx context.Context, value types.Map, diagnostics *diag.Diagnostics) map[string]string {
	converted := metadataToAPI(ctx, value, diagnostics)
	if converted == nil {
		return nil
	}
	return *converted
}

// write copies the API rule into the model, keeping the practitioner's
// spelling wherever the API returns an equivalent value in another form.
func (m *productLinkModel) write(ctx context.Context, rule *client.ResolutionRule, diagnostics *diag.Diagnostics) {
	m.ID = types.StringValue(rule.ID)
	if rule.OrganizationID != nil {
		m.OrganizationID = types.StringValue(*rule.OrganizationID)
	}
	m.ScopeType = types.StringValue(rule.ScopeType)
	// scope_id is RequiresReplace and the API canonicalises it to the short
	// ID. Overwriting a configured canonical UUID with that would read as a
	// change and plan a replacement, so a configured value is kept; only an
	// imported rule (null) takes the API's spelling.
	if m.ScopeID.IsNull() || m.ScopeID.IsUnknown() {
		m.ScopeID = nullableString(rule.ScopeID)
	}
	m.OrderIndex = types.Int64Value(rule.OrderIndex)
	m.Enabled = types.BoolValue(rule.Enabled)
	m.AbsoluteStartAt = sameInstantOr(m.AbsoluteStartAt, rule.AbsoluteStartAt)
	m.AbsoluteEndAt = sameInstantOr(m.AbsoluteEndAt, rule.AbsoluteEndAt)
	m.AnnualStartMMDD = nullableString(rule.AnnualStartMMDD)
	m.AnnualEndMMDD = nullableString(rule.AnnualEndMMDD)
	m.DaysOfWeek = int64sToSet(ctx, rule.DaysOfWeek, diagnostics)
	m.TimeOfDayStart = sameClockTimeOr(m.TimeOfDayStart, rule.TimeOfDayStart)
	m.TimeOfDayEnd = sameClockTimeOr(m.TimeOfDayEnd, rule.TimeOfDayEnd)
	m.Timezone = nullableString(rule.Timezone)
	m.LinkType = nullableString(rule.LinkType)
	m.LocationCountry = sameFoldedSetOr(ctx, m.LocationCountry, rule.LocationCountry, diagnostics)
	m.LocationRegions = sameFoldedSetOr(ctx, m.LocationRegions, rule.LocationRegions, diagnostics)
	m.LocationCities = sameFoldedSetOr(ctx, m.LocationCities, rule.LocationCities, diagnostics)
	m.DestinationType = types.StringValue(rule.DestinationType)
	m.CustomURL = nullableString(rule.CustomURL)
	m.OnCustomURLDead = types.StringValue(rule.OnCustomURLDead)
	m.SectionAnchor = nullableString(rule.SectionAnchor)
	m.Metadata = metadataToState(ctx, rule.Metadata, diagnostics)
	m.Created = types.StringValue(rule.Created)
	m.Modified = types.StringValue(rule.Modified)
}

func nullableString(value *string) types.String {
	if value == nil || *value == "" {
		return types.StringNull()
	}
	return types.StringValue(*value)
}

func setToInt64s(ctx context.Context, value types.Set, diagnostics *diag.Diagnostics) []int64 {
	if value.IsNull() || value.IsUnknown() {
		return nil
	}
	var converted []int64
	diagnostics.Append(value.ElementsAs(ctx, &converted, false)...)
	return converted
}

func setToStrings(ctx context.Context, value types.Set, diagnostics *diag.Diagnostics) []string {
	if value.IsNull() || value.IsUnknown() {
		return nil
	}
	var converted []string
	diagnostics.Append(value.ElementsAs(ctx, &converted, false)...)
	return converted
}

// int64sToSet maps a nil or empty list to a null set: the API treats both as
// "no constraint", and an empty set would diff against an omitted attribute.
func int64sToSet(ctx context.Context, values []int64, diagnostics *diag.Diagnostics) types.Set {
	if len(values) == 0 {
		return types.SetNull(types.Int64Type)
	}
	converted, conversion := types.SetValueFrom(ctx, types.Int64Type, values)
	diagnostics.Append(conversion...)
	return converted
}

// sameFoldedSetOr returns prior when it holds the same strings as the API's
// list ignoring case — the API documents these filters as case-insensitive
// and may store another casing — and the API's list otherwise.
func sameFoldedSetOr(ctx context.Context, prior types.Set, values []string, diagnostics *diag.Diagnostics) types.Set {
	if len(values) == 0 {
		return types.SetNull(types.StringType)
	}
	if !prior.IsNull() && !prior.IsUnknown() {
		var priorValues []string
		prior.ElementsAs(ctx, &priorValues, false)
		if equalFolded(priorValues, values) {
			return prior
		}
	}
	converted, conversion := types.SetValueFrom(ctx, types.StringType, values)
	diagnostics.Append(conversion...)
	return converted
}

func equalFolded(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	seen := make(map[string]int, len(left))
	for _, value := range left {
		seen[strings.ToLower(value)]++
	}
	for _, value := range right {
		key := strings.ToLower(value)
		if seen[key] == 0 {
			return false
		}
		seen[key]--
	}
	return true
}

// sameInstantOr returns prior when it names the same instant as the API's
// timestamp, which the API may re-render (a different offset, fractional
// seconds); a differing instant is real drift and the API's value wins.
func sameInstantOr(prior types.String, apiValue *string) types.String {
	if apiValue == nil || *apiValue == "" {
		return types.StringNull()
	}
	if !prior.IsNull() && !prior.IsUnknown() {
		priorTime, priorErr := time.Parse(time.RFC3339, prior.ValueString())
		apiTime, apiErr := time.Parse(time.RFC3339, *apiValue)
		if priorErr == nil && apiErr == nil && priorTime.Equal(apiTime) {
			return prior
		}
	}
	return types.StringValue(*apiValue)
}

// sameClockTimeOr is sameInstantOr for `HH:MM` values, which the API echoes as
// `HH:MM:SS`.
func sameClockTimeOr(prior types.String, apiValue *string) types.String {
	if apiValue == nil || *apiValue == "" {
		return types.StringNull()
	}
	if !prior.IsNull() && !prior.IsUnknown() {
		if clockTime(prior.ValueString()) == clockTime(*apiValue) && clockTime(*apiValue) != "" {
			return prior
		}
	}
	return types.StringValue(*apiValue)
}

// clockTime normalises HH:MM and HH:MM:SS to HH:MM:SS, or "" when it is
// neither.
func clockTime(value string) string {
	for _, layout := range []string{"15:04", "15:04:05"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.Format("15:04:05")
		}
	}
	return ""
}

// scopeIDKeptWhileScopeHolds is UseStateForUnknown for scope_id, except when
// scope_type or organization_id changes. Those force a new rule, and plain
// UseStateForUnknown would carry the old rule's scope_id (a product's, say)
// into the create of an ORGANIZATION rule left without one.
type scopeIDKeptWhileScopeHolds struct{}

func (scopeIDKeptWhileScopeHolds) Description(context.Context) string {
	return "Keeps the prior scope_id when it is not configured, unless scope_type or organization_id changes."
}

func (modifier scopeIDKeptWhileScopeHolds) MarkdownDescription(ctx context.Context) string {
	return modifier.Description(ctx)
}

func (scopeIDKeptWhileScopeHolds) PlanModifyString(ctx context.Context, request planmodifier.StringRequest, response *planmodifier.StringResponse) {
	if request.StateValue.IsNull() || !request.PlanValue.IsUnknown() || request.ConfigValue.IsUnknown() {
		return
	}
	for _, attribute := range []string{"scope_type", "organization_id"} {
		var planned, prior types.String
		response.Diagnostics.Append(request.Plan.GetAttribute(ctx, path.Root(attribute), &planned)...)
		response.Diagnostics.Append(request.State.GetAttribute(ctx, path.Root(attribute), &prior)...)
		if response.Diagnostics.HasError() || !planned.Equal(prior) {
			return
		}
	}
	response.PlanValue = request.StateValue
}
