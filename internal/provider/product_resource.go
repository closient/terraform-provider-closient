package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/closient/terraform-provider-closient/internal/client"
)

var (
	_ resource.Resource                = (*productResource)(nil)
	_ resource.ResourceWithConfigure   = (*productResource)(nil)
	_ resource.ResourceWithImportState = (*productResource)(nil)
)

// NewProductResource registers `closient_product`.
func NewProductResource() resource.Resource { return &productResource{} }

type productResource struct {
	client *client.Client
}

type productModel struct {
	ID              types.String `tfsdk:"id"`
	GTIN            types.String `tfsdk:"gtin"`
	OrganizationID  types.String `tfsdk:"organization_id"`
	ProductName     types.String `tfsdk:"product_name"`
	Brand           types.String `tfsdk:"brand"`
	Manufacturer    types.String `tfsdk:"manufacturer"`
	Description     types.String `tfsdk:"description"`
	CountryOfOrigin types.String `tfsdk:"country_of_origin"`
	NetContent      types.String `tfsdk:"net_content"`
	Ingredients     types.String `tfsdk:"ingredients"`
	GPCSegmentCode  types.String `tfsdk:"gpc_segment_code"`
	GPCFamilyCode   types.String `tfsdk:"gpc_family_code"`
	GPCClassCode    types.String `tfsdk:"gpc_class_code"`
	GPCBrickCode    types.String `tfsdk:"gpc_brick_code"`
	Metadata        types.Map    `tfsdk:"metadata"`

	NormalizedGTIN  types.String  `tfsdk:"normalized_gtin"`
	IsClaimed       types.Bool    `tfsdk:"is_claimed"`
	OwnerID         types.String  `tfsdk:"owner_id"`
	ImageURL        types.String  `tfsdk:"image_url"`
	DataSource      types.String  `tfsdk:"data_source"`
	ConfidenceScore types.Float64 `tfsdk:"confidence_score"`
}

func (r *productResource) Metadata(_ context.Context, request resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_product"
}

func (r *productResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	response.Schema = schema.Schema{
		MarkdownDescription: "A product in the Closient catalog, identified by its GTIN and claimed by an " +
			"organization.\n\n" +
			"~> **`terraform destroy` unclaims; it does not delete.** The Closient catalog is shared and " +
			"crowd-sourced — a GTIN record can be referenced by scans and open-data imports that predate your " +
			"organization. Destroying this resource calls `DELETE /products/api/v1/products/{gtin}`, which the API " +
			"documents as \"unclaim and deactivate\": your organization's ownership claim is released, the brand " +
			"link is cleared and the resolver is disabled for that GTIN. The catalog row itself survives, and a " +
			"later apply re-claims rather than re-creates it.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Internal product identifier, stable for the lifetime of the GTIN record.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"gtin": schema.StringAttribute{
				MarkdownDescription: "GTIN barcode in any GTIN-8/12/13/14 form. The API normalizes it to GTIN-14 " +
					"before storage — see `normalized_gtin` for the stored form. Changing it forces a new resource.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.LengthBetween(8, 14)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"organization_id": schema.StringAttribute{
				MarkdownDescription: "Organization to claim the product under. Optional when the API key is " +
					"already scoped to a single organization. Changing it forces a new resource — moving a claim " +
					"between organizations means unclaiming and re-claiming.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace(), stringplanmodifier.UseStateForUnknown()},
			},
			"product_name": schema.StringAttribute{
				MarkdownDescription: "Display name as marketed on the packaging.",
				Optional:            true,
				Computed:            true,
			},
			"brand": schema.StringAttribute{
				MarkdownDescription: "Brand name. Resolved by case-insensitive name lookup under the owning " +
					"organization — set it to the `name` of a `closient_brand` resource to link the two.",
				Optional: true,
				Computed: true,
			},
			"manufacturer": schema.StringAttribute{
				MarkdownDescription: "Manufacturer name. Looked up by name; a new Manufacturer record is created " +
					"if none matches.",
				Optional: true,
				Computed: true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Long-form product description.",
				Optional:            true,
				Computed:            true,
			},
			"country_of_origin": schema.StringAttribute{
				MarkdownDescription: "ISO 3166-1 alpha-2 country code where the product is made.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{stringvalidator.LengthAtMost(2)},
			},
			"net_content": schema.StringAttribute{
				MarkdownDescription: "Free-text net content as printed on the package (for example `340g`).",
				Optional:            true,
				Computed:            true,
			},
			"ingredients": schema.StringAttribute{
				MarkdownDescription: "Raw ingredient list text, verbatim from the package. The API parses this " +
					"into structured ingredient records on write.\n\n" +
					"~> Write-only. The parsed result is exposed through the product content endpoints rather " +
					"than echoed back on the product, so this attribute is never refreshed from the API and " +
					"drift in it cannot be detected.",
				Optional: true,
			},
			"gpc_segment_code": gpcAttribute("segment code (top-level classification)"),
			"gpc_family_code":  gpcAttribute("family code (parent of class)"),
			"gpc_class_code":   gpcAttribute("class code (parent of brick)"),
			"gpc_brick_code":   gpcAttribute("8-digit brick code (most specific classification)"),
			"metadata": schema.MapAttribute{
				MarkdownDescription: "Developer-attached key/value data. Up to 50 keys; keys max 40 characters, " +
					"values max 500 characters.",
				Optional:    true,
				ElementType: types.StringType,
			},

			"normalized_gtin": schema.StringAttribute{
				MarkdownDescription: "The zero-padded GTIN-14 the API stored, regardless of the form supplied in " +
					"`gtin`.",
				Computed: true,
			},
			"is_claimed": schema.BoolAttribute{
				MarkdownDescription: "Whether the GTIN is currently claimed by a brand owner.",
				Computed:            true,
			},
			"owner_id": schema.StringAttribute{
				MarkdownDescription: "Identifier of the organization holding the claim. Null when unclaimed.",
				Computed:            true,
			},
			"image_url": schema.StringAttribute{
				MarkdownDescription: "Absolute URL of the primary product image. Images are uploaded through the " +
					"product image endpoints, not managed here.",
				Computed: true,
			},
			"data_source": schema.StringAttribute{
				MarkdownDescription: "Provenance of the canonical record (for example `crowd_sourced`, " +
					"`open_food_facts`).",
				Computed: true,
			},
			"confidence_score": schema.Float64Attribute{
				MarkdownDescription: "Aggregate confidence score across canonical fields, between 0 and 1. " +
					"Recomputed by Closient as contributions arrive, so it changes without any Terraform action.",
				Computed: true,
			},
		},
	}
}

// gpcAttribute builds one of the four GS1 Global Product Classification code
// attributes, which differ only in which level of the hierarchy they name.
func gpcAttribute(level string) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: "GS1 Global Product Classification " + level + ".",
		Optional:            true,
		Computed:            true,
		Validators:          []validator.String{stringvalidator.LengthAtMost(8)},
	}
}

func (r *productResource) Configure(_ context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	r.client = clientFromResourceConfigure(request, response)
}

func (r *productResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var plan productModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	metadata := metadataToAPI(ctx, plan.Metadata, &response.Diagnostics)
	if response.Diagnostics.HasError() {
		return
	}
	organizationID := stringPointer(plan.OrganizationID)

	product, err := r.client.CreateProduct(ctx, client.ProductCreate{
		GTIN:            plan.GTIN.ValueString(),
		OrganizationID:  organizationID,
		ProductName:     plan.ProductName.ValueString(),
		Description:     plan.Description.ValueString(),
		CountryOfOrigin: plan.CountryOfOrigin.ValueString(),
		NetContent:      plan.NetContent.ValueString(),
		Ingredients:     stringPointer(plan.Ingredients),
		Metadata:        metadata,
	})

	// The Products API documents 409 on create as "the GTIN already exists —
	// use POST /products/{gtin}/claim instead". A GTIN already present in the
	// shared catalog (from a scan or an open-data import) is the common case
	// for a customer adopting the provider, so follow the documented path
	// rather than making the practitioner import first.
	if err != nil && client.IsConflict(err) {
		tflog.Info(ctx, "GTIN already present in the catalog; claiming the existing record", map[string]any{
			"gtin": plan.GTIN.ValueString(),
		})
		product, err = r.client.ClaimProduct(ctx, plan.GTIN.ValueString(), organizationID)
	}
	if err != nil {
		response.Diagnostics.AddError(errorSummary("create or claim the product", err))
		return
	}

	// Everything beyond the create payload's few fields (brand, manufacturer,
	// GPC codes) is patch-only, and the claim path above applied none of the
	// create fields at all. One PATCH reconciles both cases.
	if payload, changed := plan.updatePayload(ctx, productModel{}, &response.Diagnostics); changed {
		if response.Diagnostics.HasError() {
			return
		}
		product, err = r.client.UpdateProduct(ctx, product.GTIN, payload)
		if err != nil {
			response.Diagnostics.AddError(errorSummary("apply product attributes after create", err))
			return
		}
	}

	r.write(ctx, product, &plan, &response.Diagnostics)
	response.Diagnostics.Append(response.State.Set(ctx, &plan)...)
}

func (r *productResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var state productModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	product, err := r.client.GetProduct(ctx, state.GTIN.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError(errorSummary("read the product", err))
		return
	}

	// An unclaimed GTIN is this resource's equivalent of "gone": the catalog
	// row survives a destroy by design, so treating its continued existence as
	// "still managed" would make `terraform destroy` followed by `terraform
	// plan` report no changes when the claim is in fact released.
	if !product.IsClaimed {
		tflog.Info(ctx, "product is no longer claimed; removing from state", map[string]any{
			"gtin": product.GTIN,
		})
		response.State.RemoveResource(ctx)
		return
	}

	r.write(ctx, product, &state, &response.Diagnostics)
	response.Diagnostics.Append(response.State.Set(ctx, &state)...)
}

func (r *productResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var plan, state productModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	payload, _ := plan.updatePayload(ctx, state, &response.Diagnostics)
	if response.Diagnostics.HasError() {
		return
	}

	product, err := r.client.UpdateProduct(ctx, state.GTIN.ValueString(), payload)
	if err != nil {
		response.Diagnostics.AddError(errorSummary("update the product", err))
		return
	}

	r.write(ctx, product, &plan, &response.Diagnostics)
	response.Diagnostics.Append(response.State.Set(ctx, &plan)...)
}

func (r *productResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var state productModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	if err := r.client.DeleteProduct(ctx, state.GTIN.ValueString(), stringPointer(state.OrganizationID)); err != nil {
		if client.IsNotFound(err) {
			return
		}
		response.Diagnostics.AddError(errorSummary("unclaim the product", err))
	}
}

// ImportState takes the GTIN.
//
// Unlike closient_brand, no composite ID is needed: ProductOut carries
// `owner_id`, so the owning organization is recovered on the first refresh.
func (r *productResource) ImportState(ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("gtin"), request, response)
}

// updatePayload builds the PATCH body, reporting whether any field is set.
//
// prior is the last-known state, used to distinguish "never set" from "removed
// from config": the API leaves null fields unchanged, so a removed attribute
// has to be sent as "" to actually clear it.
func (m productModel) updatePayload(ctx context.Context, prior productModel, diagnostics *diag.Diagnostics) (client.ProductUpdate, bool) {
	payload := client.ProductUpdate{
		ProductName:     clearableString(m.ProductName, prior.ProductName),
		Brand:           clearableString(m.Brand, prior.Brand),
		Manufacturer:    clearableString(m.Manufacturer, prior.Manufacturer),
		Description:     clearableString(m.Description, prior.Description),
		CountryOfOrigin: clearableString(m.CountryOfOrigin, prior.CountryOfOrigin),
		NetContent:      clearableString(m.NetContent, prior.NetContent),
		GPCSegmentCode:  clearableString(m.GPCSegmentCode, prior.GPCSegmentCode),
		GPCFamilyCode:   clearableString(m.GPCFamilyCode, prior.GPCFamilyCode),
		GPCClassCode:    clearableString(m.GPCClassCode, prior.GPCClassCode),
		GPCBrickCode:    clearableString(m.GPCBrickCode, prior.GPCBrickCode),
		Ingredients:     stringPointer(m.Ingredients),
		Metadata:        metadataToAPI(ctx, m.Metadata, diagnostics),
	}
	if payload.Metadata == nil && !prior.Metadata.IsNull() {
		empty := map[string]string{}
		payload.Metadata = &empty
	}

	changed := payload.ProductName != nil || payload.Brand != nil || payload.Manufacturer != nil ||
		payload.Description != nil || payload.CountryOfOrigin != nil || payload.NetContent != nil ||
		payload.GPCSegmentCode != nil || payload.GPCFamilyCode != nil || payload.GPCClassCode != nil ||
		payload.GPCBrickCode != nil || payload.Ingredients != nil || payload.Metadata != nil
	return payload, changed
}

func (r *productResource) write(ctx context.Context, product *client.Product, model *productModel, diagnostics *diag.Diagnostics) {
	model.ID = types.StringValue(product.ID)
	model.NormalizedGTIN = types.StringValue(product.GTIN)
	model.ProductName = types.StringValue(product.ProductName)
	model.Brand = types.StringValue(product.Brand)
	model.Manufacturer = types.StringValue(product.Manufacturer)
	model.Description = types.StringValue(product.Description)
	model.CountryOfOrigin = types.StringValue(product.CountryOfOrigin)
	model.NetContent = types.StringValue(product.NetContent)
	model.GPCSegmentCode = types.StringValue(product.GPCSegmentCode)
	model.GPCFamilyCode = types.StringValue(product.GPCFamilyCode)
	model.GPCClassCode = types.StringValue(product.GPCClassCode)
	model.GPCBrickCode = types.StringValue(product.GPCBrickCode)
	model.ImageURL = types.StringValue(product.ImageURL)
	model.DataSource = types.StringValue(product.DataSource)
	model.ConfidenceScore = types.Float64Value(product.ConfidenceScore)
	model.IsClaimed = types.BoolValue(product.IsClaimed)
	model.Metadata = metadataToState(ctx, product.Metadata, diagnostics)

	// `gtin` is what the practitioner wrote (GTIN-8/12/13/14); never overwrite
	// it with the normalized form, or every apply would diff against config.
	if model.GTIN.IsNull() || model.GTIN.IsUnknown() {
		model.GTIN = types.StringValue(product.GTIN)
	}

	if product.OwnerID == nil {
		model.OwnerID = types.StringNull()
	} else {
		model.OwnerID = types.StringValue(*product.OwnerID)
	}
	// On import the practitioner supplied only the GTIN, so recover the
	// claiming organization from the API rather than leaving it unknown.
	if model.OrganizationID.IsNull() || model.OrganizationID.IsUnknown() {
		model.OrganizationID = model.OwnerID
	}
}
