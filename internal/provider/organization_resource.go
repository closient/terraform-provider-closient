package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/closient/terraform-provider-closient/internal/client"
)

var (
	_ resource.Resource                = (*organizationResource)(nil)
	_ resource.ResourceWithConfigure   = (*organizationResource)(nil)
	_ resource.ResourceWithImportState = (*organizationResource)(nil)
)

// NewOrganizationResource registers `closient_organization`.
func NewOrganizationResource() resource.Resource { return &organizationResource{} }

type organizationResource struct {
	client *client.Client
}

type organizationModel struct {
	ID       types.String `tfsdk:"id"`
	Name     types.String `tfsdk:"name"`
	Country  types.String `tfsdk:"country"`
	IsBrand  types.Bool   `tfsdk:"is_brand"`
	Metadata types.Map    `tfsdk:"metadata"`
	APIKey   types.String `tfsdk:"api_key"`
}

// scoped returns a context whose requests use the organization's founding key
// when the state holds one. The provider's own key acts only on its own
// organization, so without the founding key every call for an organization
// this resource created is refused with 404.
func (m organizationModel) scoped(ctx context.Context) context.Context {
	return client.WithRequestAPIKey(ctx, m.APIKey.ValueString())
}

// errorSummary names a refused founding key. Every call for an organization
// this resource created goes out with that key, so once it is revoked or
// rotated outside Terraform the generic "check your API key" advice would
// point at the provider's key, which is not the one being refused.
func (m organizationModel) errorSummary(operation string, err error) (string, string) {
	if m.APIKey.ValueString() == "" || !client.IsUnauthorized(err) {
		return errorSummary(operation, err)
	}
	return "Closient API refused the organization's founding key",
		"While attempting to " + operation + " " + m.ID.ValueString() + ", the API refused the founding key kept " +
			"in this resource's api_key, most likely because it was revoked or rotated outside Terraform. Remove " +
			"the organization from state with `terraform state rm`, then `terraform import` it from a configuration " +
			"whose provider uses an API key of that organization.\n\n" + err.Error()
}

func (r *organizationResource) Metadata(_ context.Context, request resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_organization"
}

func (r *organizationResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	response.Schema = schema.Schema{
		MarkdownDescription: "A Closient organization — the tenant that owns brands, product claims, and API keys. " +
			"Every other resource in this provider is scoped to one.\n\n" +
			"An API key acts only on its own organization. This resource creates a new one, manages it with " +
			"the founding key the API returns (`api_key`); the provider's own key cannot see it. Manage the new " +
			"organization's brands, products and links from a configuration whose provider uses that key.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "URL-safe 22-character identifier, stable for the organization's lifetime.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Organization display name.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 255)},
			},
			"country": schema.StringAttribute{
				MarkdownDescription: "ISO 3166-1 alpha-2 country code (`US`, `CA`, `GB`). Case-insensitive on " +
					"input; the API normalizes it to upper case, so write it upper-case in config to avoid a " +
					"permanent diff.",
				Required:   true,
				Validators: []validator.String{stringvalidator.LengthBetween(2, 2)},
			},
			"is_brand": schema.BoolAttribute{
				MarkdownDescription: "Whether this organization is a brand owner with authority over product " +
					"content. Defaults to `false`.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
			},
			"metadata": schema.MapAttribute{
				MarkdownDescription: "Developer-attached key/value data. Up to 50 keys; keys max 40 characters, " +
					"values max 500 characters.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"api_key": schema.StringAttribute{
				MarkdownDescription: "The organization's founding API key (manager role), which the API returns " +
					"once when this resource creates the organization. An API key acts only on its own " +
					"organization, so the provider reads, changes and deletes this organization with it, " +
					"not with the provider's `api_key`. Store state securely. Null for an imported " +
					"organization, which must then be the provider key's own organization.",
				Computed:      true,
				Sensitive:     true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *organizationResource) Configure(_ context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	r.client = clientFromResourceConfigure(request, response)
}

func (r *organizationResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var plan organizationModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	created, err := r.client.CreateOrganization(ctx, client.OrganizationCreate{
		Name:    plan.Name.ValueString(),
		Country: plan.Country.ValueString(),
		IsBrand: plan.IsBrand.ValueBool(),
	})
	if err != nil {
		response.Diagnostics.AddError(errorSummary("create the organization", err))
		return
	}
	// The founding key is shown once; keep it before anything else can fail.
	if created.APIKey != "" {
		plan.APIKey = types.StringValue(created.APIKey)
	} else {
		plan.APIKey = types.StringNull()
	}
	organization := &created.Organization

	// Metadata is not accepted by the create endpoint (OrganizationCreate has
	// no metadata field) — only by update. Apply it in a second call so the
	// resource honours the attribute on first apply rather than silently
	// dropping it.
	if metadata := metadataToAPI(ctx, plan.Metadata, &response.Diagnostics); metadata != nil {
		if response.Diagnostics.HasError() {
			return
		}
		organization, err = r.client.UpdateOrganization(plan.scoped(ctx), created.ID, client.OrganizationUpdate{Metadata: metadata})
		if err != nil {
			// The organization exists: record it, founding key included.
			// Terraform marks a resource whose create errored as tainted, so
			// the next apply tombstones it with that key and creates a fresh
			// one; without this record the organization and its key would leak.
			r.write(ctx, &created.Organization, &plan, &response.Diagnostics)
			plan.Metadata = types.MapNull(types.StringType)
			response.Diagnostics.Append(response.State.Set(ctx, &plan)...)
			response.Diagnostics.AddError(errorSummary("attach metadata to the newly created organization", err))
			return
		}
	}

	r.write(ctx, organization, &plan, &response.Diagnostics)
	response.Diagnostics.Append(response.State.Set(ctx, &plan)...)
}

func (r *organizationResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var state organizationModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	organization, err := r.client.GetOrganization(state.scoped(ctx), state.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			// Deleted outside Terraform: drop it from state so the next plan
			// proposes recreating it.
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError(state.errorSummary("read the organization", err))
		return
	}

	r.write(ctx, organization, &state, &response.Diagnostics)
	response.Diagnostics.Append(response.State.Set(ctx, &state)...)
}

func (r *organizationResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var plan, state organizationModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	isBrand := plan.IsBrand.ValueBool()
	payload := client.OrganizationUpdate{
		Name:     stringPointer(plan.Name),
		Country:  stringPointer(plan.Country),
		IsBrand:  &isBrand,
		Metadata: metadataToAPI(ctx, plan.Metadata, &response.Diagnostics),
	}
	if response.Diagnostics.HasError() {
		return
	}
	// A metadata attribute removed from config must clear server-side
	// metadata, not leave it behind. The API documents `{}` as the clear
	// signal, so send it explicitly rather than omitting the field.
	if payload.Metadata == nil && !state.Metadata.IsNull() {
		empty := map[string]string{}
		payload.Metadata = &empty
	}

	updated, err := r.client.UpdateOrganization(state.scoped(ctx), state.ID.ValueString(), payload)
	if err != nil {
		response.Diagnostics.AddError(state.errorSummary("update the organization", err))
		return
	}

	r.write(ctx, updated, &plan, &response.Diagnostics)
	response.Diagnostics.Append(response.State.Set(ctx, &plan)...)
}

func (r *organizationResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var state organizationModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	if err := r.client.DeleteOrganization(state.scoped(ctx), state.ID.ValueString()); err != nil {
		if client.IsNotFound(err) {
			return
		}
		response.Diagnostics.AddError(state.errorSummary("delete the organization", err))
	}
}

func (r *organizationResource) ImportState(ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), request, response)
}

// write copies an API organization onto the Terraform model.
func (r *organizationResource) write(ctx context.Context, organization *client.Organization, model *organizationModel, diagnostics *diag.Diagnostics) {
	model.ID = types.StringValue(organization.ID)
	model.Name = types.StringValue(organization.Name)
	model.Country = types.StringValue(organization.Country)
	model.IsBrand = types.BoolValue(organization.IsBrand)
	model.Metadata = metadataToState(ctx, organization.Metadata, diagnostics)
}
