package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/closient/terraform-provider-closient/internal/client"
)

var (
	_ resource.Resource                = (*brandResource)(nil)
	_ resource.ResourceWithConfigure   = (*brandResource)(nil)
	_ resource.ResourceWithImportState = (*brandResource)(nil)
)

// NewBrandResource registers `closient_brand`.
func NewBrandResource() resource.Resource { return &brandResource{} }

type brandResource struct {
	client *client.Client
}

type brandModel struct {
	ID             types.String `tfsdk:"id"`
	OrganizationID types.String `tfsdk:"organization_id"`
	Name           types.String `tfsdk:"name"`
	Website        types.String `tfsdk:"website"`
	Description    types.String `tfsdk:"description"`
	Instagram      types.String `tfsdk:"instagram"`
	Facebook       types.String `tfsdk:"facebook"`
	Twitter        types.String `tfsdk:"twitter"`
	LinkedIn       types.String `tfsdk:"linkedin"`
	YouTube        types.String `tfsdk:"youtube"`
	TikTok         types.String `tfsdk:"tiktok"`
	Pinterest      types.String `tfsdk:"pinterest"`
	Threads        types.String `tfsdk:"threads"`
	Metadata       types.Map    `tfsdk:"metadata"`
	LogoURL        types.String `tfsdk:"logo_url"`
	HasSocialLinks types.Bool   `tfsdk:"has_social_links"`
	Created        types.String `tfsdk:"created"`
}

func (r *brandResource) Metadata(_ context.Context, request resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_brand"
}

// socialAttribute builds the schema entry for one social-media handle field.
// They are identical apart from the network name, and spelling out eight
// near-copies invites the classic bug where one of them silently references
// the wrong attribute.
func socialAttribute(network string) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: fmt.Sprintf("%s profile URL or handle for the brand.", network),
		Optional:            true,
	}
}

func (r *brandResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	response.Schema = schema.Schema{
		MarkdownDescription: "A brand owned by a Closient organization. Products reference brands by name; a brand " +
			"carries the marketing identity (website, description, logo, social profiles) shown on hosted product " +
			"pages.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "URL-safe 22-character brand identifier.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"organization_id": schema.StringAttribute{
				MarkdownDescription: "Identifier of the organization that owns this brand. Changing it forces a " +
					"new brand, because the API has no move-between-organizations operation.\n\n" +
					"~> **Import note.** The brand read endpoint does not return the owning organization, so this " +
					"attribute cannot be discovered on refresh. Import a brand with the composite ID " +
					"`<organization_id>/<brand_id>` — importing a bare brand ID would leave this null and make the " +
					"next plan propose a destroy-and-recreate.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Brand display name. Products link to a brand by this name.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 255)},
			},
			"website": schema.StringAttribute{
				MarkdownDescription: "Brand website URL.",
				Optional:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Brand description.",
				Optional:            true,
			},
			"instagram": socialAttribute("Instagram"),
			"facebook":  socialAttribute("Facebook"),
			"twitter":   socialAttribute("X (Twitter)"),
			"linkedin":  socialAttribute("LinkedIn"),
			"youtube":   socialAttribute("YouTube"),
			"tiktok":    socialAttribute("TikTok"),
			"pinterest": socialAttribute("Pinterest"),
			"threads":   socialAttribute("Threads"),
			"metadata": schema.MapAttribute{
				MarkdownDescription: "Developer-attached key/value data. Up to 50 keys; keys max 40 characters, " +
					"values max 500 characters.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"logo_url": schema.StringAttribute{
				MarkdownDescription: "URL of the brand logo image. Read-only here: logo upload is a multipart " +
					"endpoint (`POST /brands/api/v1/brands/{id}/logo`) rather than a JSON field.",
				Computed: true,
			},
			"has_social_links": schema.BoolAttribute{
				MarkdownDescription: "Whether the brand has any social media links set.",
				Computed:            true,
			},
			"created": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp of when the brand was created.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *brandResource) Configure(_ context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	r.client = clientFromResourceConfigure(request, response)
}

func (r *brandResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var plan brandModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	metadata := metadataToAPI(ctx, plan.Metadata, &response.Diagnostics)
	if response.Diagnostics.HasError() {
		return
	}

	created, err := r.client.CreateBrand(ctx, client.BrandCreate{
		OrganizationID: plan.OrganizationID.ValueString(),
		Name:           plan.Name.ValueString(),
		Website:        plan.Website.ValueString(),
		Description:    plan.Description.ValueString(),
		Metadata:       metadata,
	})
	if err != nil {
		response.Diagnostics.AddError(errorSummary("create the brand", err))
		return
	}

	// The create endpoint (BrandCreateIn) accepts only name, website,
	// description and metadata. Social handles are update-only, so a config
	// that sets them needs a follow-up PATCH or they would be dropped on the
	// first apply and only appear after a second one.
	if socialUpdate, hasSocial := plan.socialPayload(); hasSocial {
		created, err = r.client.UpdateBrand(ctx, created.ID, socialUpdate)
		if err != nil {
			response.Diagnostics.AddError(errorSummary("set social links on the newly created brand", err))
			return
		}
	}

	r.write(ctx, created, &plan, &response.Diagnostics)
	response.Diagnostics.Append(response.State.Set(ctx, &plan)...)
}

func (r *brandResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var state brandModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	brand, err := r.client.GetBrand(ctx, state.ID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError(errorSummary("read the brand", err))
		return
	}

	r.write(ctx, brand, &state, &response.Diagnostics)
	response.Diagnostics.Append(response.State.Set(ctx, &state)...)
}

func (r *brandResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var plan, state brandModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	payload := client.BrandUpdate{
		Name:        stringPointer(plan.Name),
		Website:     clearableString(plan.Website, state.Website),
		Description: clearableString(plan.Description, state.Description),
		Instagram:   clearableString(plan.Instagram, state.Instagram),
		Facebook:    clearableString(plan.Facebook, state.Facebook),
		Twitter:     clearableString(plan.Twitter, state.Twitter),
		LinkedIn:    clearableString(plan.LinkedIn, state.LinkedIn),
		YouTube:     clearableString(plan.YouTube, state.YouTube),
		TikTok:      clearableString(plan.TikTok, state.TikTok),
		Pinterest:   clearableString(plan.Pinterest, state.Pinterest),
		Threads:     clearableString(plan.Threads, state.Threads),
		Metadata:    metadataToAPI(ctx, plan.Metadata, &response.Diagnostics),
	}
	if response.Diagnostics.HasError() {
		return
	}
	if payload.Metadata == nil && !state.Metadata.IsNull() {
		empty := map[string]string{}
		payload.Metadata = &empty
	}

	updated, err := r.client.UpdateBrand(ctx, state.ID.ValueString(), payload)
	if err != nil {
		response.Diagnostics.AddError(errorSummary("update the brand", err))
		return
	}

	r.write(ctx, updated, &plan, &response.Diagnostics)
	response.Diagnostics.Append(response.State.Set(ctx, &plan)...)
}

func (r *brandResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var state brandModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	if err := r.client.DeleteBrand(ctx, state.ID.ValueString()); err != nil {
		if client.IsNotFound(err) {
			return
		}
		response.Diagnostics.AddError(errorSummary("delete the brand", err))
	}
}

// ImportState accepts `<organization_id>/<brand_id>`.
//
// The composite form is mandatory rather than a convenience: GET
// /brands/api/v1/brands/{id} returns no organization, so a bare-ID import
// would leave organization_id null while config sets it — and since that
// attribute is RequiresReplace, the very next plan would propose destroying
// the imported brand. Failing loudly here beats a silent destroy.
func (r *brandResource) ImportState(ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse) {
	organizationID, brandID, found := strings.Cut(request.ID, "/")
	if !found || organizationID == "" || brandID == "" {
		response.Diagnostics.AddError(
			"Invalid import ID for closient_brand",
			fmt.Sprintf(
				"Expected `<organization_id>/<brand_id>`, got %q.\n\n"+
					"The brand read endpoint does not return the owning organization, so it has to be supplied at "+
					"import time. Without it the next plan would propose replacing the imported brand.",
				request.ID,
			),
		)
		return
	}

	response.Diagnostics.Append(response.State.SetAttribute(ctx, path.Root("id"), brandID)...)
	response.Diagnostics.Append(response.State.SetAttribute(ctx, path.Root("organization_id"), organizationID)...)
}

// socialPayload collects the social handles set in config, reporting whether
// any were set at all.
func (m brandModel) socialPayload() (client.BrandUpdate, bool) {
	payload := client.BrandUpdate{
		Instagram: stringPointer(m.Instagram),
		Facebook:  stringPointer(m.Facebook),
		Twitter:   stringPointer(m.Twitter),
		LinkedIn:  stringPointer(m.LinkedIn),
		YouTube:   stringPointer(m.YouTube),
		TikTok:    stringPointer(m.TikTok),
		Pinterest: stringPointer(m.Pinterest),
		Threads:   stringPointer(m.Threads),
	}
	set := payload.Instagram != nil || payload.Facebook != nil || payload.Twitter != nil ||
		payload.LinkedIn != nil || payload.YouTube != nil || payload.TikTok != nil ||
		payload.Pinterest != nil || payload.Threads != nil
	return payload, set
}

// clearableString handles an Optional string that the practitioner removed
// from config.
//
// The API treats null as "leave unchanged", so simply omitting a removed
// attribute would leave the old value on the server forever. When the plan is
// null but state held a value, send "" explicitly to clear it.
func clearableString(planned, prior types.String) *string {
	if pointer := stringPointer(planned); pointer != nil {
		return pointer
	}
	if prior.IsNull() {
		return nil
	}
	empty := ""
	return &empty
}

func (r *brandResource) write(ctx context.Context, brand *client.Brand, model *brandModel, diagnostics *diag.Diagnostics) {
	model.ID = types.StringValue(brand.ID)
	model.Name = types.StringValue(brand.Name)
	model.Website = optionalString(brand.Website, model.Website)
	model.Description = optionalString(brand.Description, model.Description)
	model.Instagram = optionalString(brand.Instagram, model.Instagram)
	model.Facebook = optionalString(brand.Facebook, model.Facebook)
	model.Twitter = optionalString(brand.Twitter, model.Twitter)
	model.LinkedIn = optionalString(brand.LinkedIn, model.LinkedIn)
	model.YouTube = optionalString(brand.YouTube, model.YouTube)
	model.TikTok = optionalString(brand.TikTok, model.TikTok)
	model.Pinterest = optionalString(brand.Pinterest, model.Pinterest)
	model.Threads = optionalString(brand.Threads, model.Threads)
	model.HasSocialLinks = types.BoolValue(brand.HasSocialLinks)
	model.Created = types.StringValue(brand.Created)
	model.Metadata = metadataToState(ctx, brand.Metadata, diagnostics)

	if brand.LogoURL == nil {
		model.LogoURL = types.StringNull()
	} else {
		model.LogoURL = types.StringValue(*brand.LogoURL)
	}
}
