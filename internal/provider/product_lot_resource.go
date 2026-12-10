package provider

import (
	"context"
	"math"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/closient/terraform-provider-closient/internal/client"
)

var (
	_ resource.Resource                = (*productLotResource)(nil)
	_ resource.ResourceWithConfigure   = (*productLotResource)(nil)
	_ resource.ResourceWithImportState = (*productLotResource)(nil)
)

// NewProductLotResource registers `closient_product_lot`.
func NewProductLotResource() resource.Resource { return &productLotResource{} }

type productLotResource struct {
	client *client.Client
}

type productLotModel struct {
	ID                  types.String `tfsdk:"id"`
	Name                types.String `tfsdk:"name"`
	Description         types.String `tfsdk:"description"`
	TargetField         types.String `tfsdk:"target_field"`
	FormatString        types.String `tfsdk:"format_string"`
	CharacterSet        types.String `tfsdk:"character_set"`
	CheckDigitAlgorithm types.String `tfsdk:"check_digit_algorithm"`
	ResetCondition      types.String `tfsdk:"reset_condition"`
	ResetThreshold      types.Int64  `tfsdk:"reset_threshold"`
	ScopeKind           types.String `tfsdk:"scope_kind"`
	StartingValue       types.Int64  `tfsdk:"starting_value"`
	MaxCollisionRetries types.Int64  `tfsdk:"max_collision_retries"`
	Version             types.Int64  `tfsdk:"version"`
	IsArchived          types.Bool   `tfsdk:"is_archived"`
	Created             types.String `tfsdk:"created"`
	Modified            types.String `tfsdk:"modified"`
}

func (r *productLotResource) Metadata(_ context.Context, request resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_product_lot"
}

func (r *productLotResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	response.Schema = schema.Schema{
		MarkdownDescription: "A lot-number template: the recipe (format string, character set, check digit, counter " +
			"scope and reset rules) that Closient uses to generate GS1 lot identifiers for the organization behind " +
			"the API key.\n\n" +
			"~> **Destroy archives; it does not delete.** The Closient API has no DELETE for lot templates and no " +
			"way to unarchive one. `terraform destroy` calls `POST /products/api/v1/lots/templates/{id}/archive/`, " +
			"after which the template can no longer generate runs but its history (and every run generated from " +
			"it) is retained. An archived template is treated as gone: a later refresh removes it from state, and " +
			"re-applying the same configuration creates a **new** template rather than reviving the old one.\n\n" +
			"~> **Runs are not a Terraform resource.** Generating a lot run (`POST /lots/runs/`, then `commit` or " +
			"`discard`) is an operation that consumes counter values and emits identifiers, not a desired end " +
			"state. Run it from your production tooling against this template's `id`; the provider deliberately " +
			"does not model it.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "URL-safe 22-character template identifier.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Human-readable template name.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Free-text notes about the template.",
				Optional:            true,
			},
			"target_field": schema.StringAttribute{
				MarkdownDescription: "Which GS1 field the generated identifiers populate: `lot` or `serial`. Only " +
					"`lot` can currently generate runs. The API cannot change it after creation, so changing it " +
					"forces a new template.",
				Optional:      true,
				Computed:      true,
				Default:       stringdefault.StaticString("lot"),
				Validators:    []validator.String{stringvalidator.OneOf("lot", "serial")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"format_string": schema.StringAttribute{
				MarkdownDescription: "Token format, for example `LOT-{YYYY}{JJJ}-{####}`. The API validates it " +
					"against the target field's constraints.",
				Required: true,
			},
			"character_set": schema.StringAttribute{
				MarkdownDescription: "Alphabet identifier or literal characters. Defaults to `GS1_AI82`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("GS1_AI82"),
			},
			"check_digit_algorithm": schema.StringAttribute{
				MarkdownDescription: "Check character appended after token expansion: `none`, `mod10` or " +
					"`iso7064_11_2`.",
				Optional:   true,
				Computed:   true,
				Default:    stringdefault.StaticString("none"),
				Validators: []validator.String{stringvalidator.OneOf("none", "mod10", "iso7064_11_2")},
			},
			"reset_condition": schema.StringAttribute{
				MarkdownDescription: "When the counter returns to `starting_value`: `never`, `daily`, `weekly`, " +
					"`monthly`, `on_product_change`, `on_count_reached` or `manual`.",
				Optional: true,
				Computed: true,
				Default:  stringdefault.StaticString("never"),
				Validators: []validator.String{stringvalidator.OneOf(
					"never", "daily", "weekly", "monthly", "on_product_change", "on_count_reached", "manual",
				)},
			},
			"reset_threshold": schema.Int64Attribute{
				MarkdownDescription: "The count that triggers a reset. Required by the API when `reset_condition` " +
					"is `on_count_reached`.\n\n" +
					"~> The update endpoint ignores null, so removing this attribute from configuration cannot " +
					"clear a threshold that is already set; the previous value stays in force.",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.Int64{int64validator.Between(1, math.MaxInt32)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"scope_kind": schema.StringAttribute{
				MarkdownDescription: "How the counter is partitioned: `global`, `per_product`, " +
					"`per_product_per_date_bucket` or `tag`.",
				Optional: true,
				Computed: true,
				Default:  stringdefault.StaticString("per_product"),
				Validators: []validator.String{stringvalidator.OneOf(
					"global", "per_product", "per_product_per_date_bucket", "tag",
				)},
			},
			"starting_value": schema.Int64Attribute{
				MarkdownDescription: "Counter value used after a reset (the first sequence emitted).",
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(1),
			},
			"max_collision_retries": schema.Int64Attribute{
				MarkdownDescription: "Soft-retry budget per identifier for random-source tokens before a hard " +
					"collision.",
				Optional: true,
				Computed: true,
				Default:  int64default.StaticInt64(5),
			},
			"version": schema.Int64Attribute{
				MarkdownDescription: "Current template version. The API bumps it on a format-affecting edit while " +
					"the template is in use.",
				Computed: true,
			},
			"is_archived": schema.BoolAttribute{
				MarkdownDescription: "Whether the template is archived. Always `false` for a template in state: an " +
					"archived template is removed from state on refresh.",
				Computed: true,
			},
			"created": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp of when the template was created.",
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

func (r *productLotResource) Configure(_ context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	r.client = clientFromResourceConfigure(request, response)
}

func (r *productLotResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var plan productLotModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	created, err := r.client.CreateLotTemplate(ctx, client.LotTemplateCreate{
		Name:                plan.Name.ValueString(),
		FormatString:        plan.FormatString.ValueString(),
		TargetField:         plan.TargetField.ValueString(),
		Description:         plan.Description.ValueString(),
		CharacterSet:        plan.CharacterSet.ValueString(),
		CheckDigitAlgorithm: plan.CheckDigitAlgorithm.ValueString(),
		ResetCondition:      plan.ResetCondition.ValueString(),
		ResetThreshold:      int64Pointer(plan.ResetThreshold),
		ScopeKind:           plan.ScopeKind.ValueString(),
		StartingValue:       int64Pointer(plan.StartingValue),
		MaxCollisionRetries: int64Pointer(plan.MaxCollisionRetries),
	})
	if err != nil {
		response.Diagnostics.AddError(errorSummary("create the lot template", err))
		return
	}

	plan.write(created)
	response.Diagnostics.Append(response.State.Set(ctx, &plan)...)
}

func (r *productLotResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var state productLotModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	template, err := r.client.GetLotTemplate(ctx, state.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError(errorSummary("read the lot template", err))
		return
	}

	// Destroy archives, and GET keeps returning an archived template with 200.
	// Without this check a refresh after destroy would re-read the archived row
	// and report no changes for a template that can no longer generate.
	if template.IsArchived {
		response.State.RemoveResource(ctx)
		return
	}

	state.write(template)
	response.Diagnostics.Append(response.State.Set(ctx, &state)...)
}

func (r *productLotResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var plan, state productLotModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	updated, err := r.client.UpdateLotTemplate(ctx, state.ID.ValueString(), client.LotTemplatePatch{
		Name:                stringPointer(plan.Name),
		FormatString:        stringPointer(plan.FormatString),
		Description:         clearableString(plan.Description, state.Description),
		CharacterSet:        stringPointer(plan.CharacterSet),
		CheckDigitAlgorithm: stringPointer(plan.CheckDigitAlgorithm),
		ResetCondition:      stringPointer(plan.ResetCondition),
		ResetThreshold:      int64Pointer(plan.ResetThreshold),
		ScopeKind:           stringPointer(plan.ScopeKind),
		StartingValue:       int64Pointer(plan.StartingValue),
		MaxCollisionRetries: int64Pointer(plan.MaxCollisionRetries),
	})
	if err != nil {
		response.Diagnostics.AddError(errorSummary("update the lot template", err))
		return
	}

	plan.ID = state.ID
	plan.write(updated)
	response.Diagnostics.Append(response.State.Set(ctx, &plan)...)
}

// Delete archives the template. The API offers nothing stronger.
func (r *productLotResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var state productLotModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	if _, err := r.client.ArchiveLotTemplate(ctx, state.ID.ValueString()); err != nil {
		if client.IsNotFound(err) {
			return
		}
		response.Diagnostics.AddError(errorSummary("archive the lot template", err))
	}
}

// ImportState accepts the bare template ID: unlike a brand, a template's read
// response carries every attribute, and no organization is needed in the path.
func (r *productLotResource) ImportState(ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse) {
	response.Diagnostics.Append(response.State.SetAttribute(ctx, path.Root("id"), request.ID)...)
}

// write copies an API template into the model.
func (m *productLotModel) write(template *client.LotTemplate) {
	m.ID = types.StringValue(template.ID)
	m.Name = types.StringValue(template.Name)
	m.Description = optionalString(template.Description, m.Description)
	m.TargetField = types.StringValue(template.TargetField)
	m.FormatString = types.StringValue(template.FormatString)
	m.CharacterSet = types.StringValue(template.CharacterSet)
	m.CheckDigitAlgorithm = types.StringValue(template.CheckDigitAlgorithm)
	m.ResetCondition = types.StringValue(template.ResetCondition)
	if template.ResetThreshold == nil {
		m.ResetThreshold = types.Int64Null()
	} else {
		m.ResetThreshold = types.Int64Value(*template.ResetThreshold)
	}
	m.ScopeKind = types.StringValue(template.ScopeKind)
	m.StartingValue = types.Int64Value(template.StartingValue)
	m.MaxCollisionRetries = types.Int64Value(template.MaxCollisionRetries)
	m.Version = types.Int64Value(template.Version)
	m.IsArchived = types.BoolValue(template.IsArchived)
	m.Created = types.StringValue(template.Created)
	m.Modified = types.StringValue(template.Modified)
}
