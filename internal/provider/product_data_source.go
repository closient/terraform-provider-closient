package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/closient/terraform-provider-closient/internal/client"
)

var (
	_ datasource.DataSource              = (*productDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*productDataSource)(nil)
)

// NewProductDataSource registers the `closient_product` data source.
func NewProductDataSource() datasource.DataSource { return &productDataSource{} }

type productDataSource struct {
	client *client.Client
}

type productDataSourceModel struct {
	GTIN            types.String  `tfsdk:"gtin"`
	ID              types.String  `tfsdk:"id"`
	NormalizedGTIN  types.String  `tfsdk:"normalized_gtin"`
	ProductName     types.String  `tfsdk:"product_name"`
	Brand           types.String  `tfsdk:"brand"`
	Manufacturer    types.String  `tfsdk:"manufacturer"`
	Description     types.String  `tfsdk:"description"`
	CountryOfOrigin types.String  `tfsdk:"country_of_origin"`
	NetContent      types.String  `tfsdk:"net_content"`
	ImageURL        types.String  `tfsdk:"image_url"`
	IsClaimed       types.Bool    `tfsdk:"is_claimed"`
	OwnerID         types.String  `tfsdk:"owner_id"`
	DataSource      types.String  `tfsdk:"data_source"`
	ConfidenceScore types.Float64 `tfsdk:"confidence_score"`
	GPCSegmentCode  types.String  `tfsdk:"gpc_segment_code"`
	GPCFamilyCode   types.String  `tfsdk:"gpc_family_code"`
	GPCClassCode    types.String  `tfsdk:"gpc_class_code"`
	GPCBrickCode    types.String  `tfsdk:"gpc_brick_code"`
	Metadata        types.Map     `tfsdk:"metadata"`
}

func (d *productDataSource) Metadata(_ context.Context, request datasource.MetadataRequest, response *datasource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_product"
}

func (d *productDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, response *datasource.SchemaResponse) {
	response.Schema = schema.Schema{
		MarkdownDescription: "Look up a product in the Closient catalog by GTIN.\n\n" +
			"The catalog is shared, so this resolves GTINs your organization has not claimed as well as ones it " +
			"has — check `is_claimed` and `owner_id` before assuming ownership.",
		Attributes: map[string]schema.Attribute{
			"gtin": schema.StringAttribute{
				MarkdownDescription: "GTIN barcode in any GTIN-8/12/13/14 form.",
				Required:            true,
			},
			"id":                computedString("Internal product identifier."),
			"normalized_gtin":   computedString("The zero-padded GTIN-14 the API stores."),
			"product_name":      computedString("Display name of the product."),
			"brand":             computedString("Brand name resolved from the linked brand record."),
			"manufacturer":      computedString("Manufacturer name resolved from the linked manufacturer record."),
			"description":       computedString("Long-form product description."),
			"country_of_origin": computedString("ISO 3166-1 alpha-2 country code where the product is made."),
			"net_content":       computedString("Free-text net content as printed on the package."),
			"image_url":         computedString("Absolute URL of the primary product image."),
			"owner_id":          computedString("Identifier of the organization holding the claim; null when unclaimed."),
			"data_source":       computedString("Provenance of the canonical record."),
			"gpc_segment_code":  computedString("GS1 Global Product Classification segment code."),
			"gpc_family_code":   computedString("GS1 Global Product Classification family code."),
			"gpc_class_code":    computedString("GS1 Global Product Classification class code."),
			"gpc_brick_code":    computedString("GS1 Global Product Classification brick code."),
			"is_claimed": schema.BoolAttribute{
				MarkdownDescription: "Whether the GTIN has been claimed by a brand owner.",
				Computed:            true,
			},
			"confidence_score": schema.Float64Attribute{
				MarkdownDescription: "Aggregate confidence score across canonical fields, between 0 and 1.",
				Computed:            true,
			},
			"metadata": schema.MapAttribute{
				MarkdownDescription: "Developer-attached key/value data.",
				Computed:            true,
				ElementType:         types.StringType,
			},
		},
	}
}

func (d *productDataSource) Configure(_ context.Context, request datasource.ConfigureRequest, response *datasource.ConfigureResponse) {
	d.client = clientFromDataSourceConfigure(request, response)
}

func (d *productDataSource) Read(ctx context.Context, request datasource.ReadRequest, response *datasource.ReadResponse) {
	var config productDataSourceModel
	response.Diagnostics.Append(request.Config.Get(ctx, &config)...)
	if response.Diagnostics.HasError() {
		return
	}

	product, err := d.client.GetProduct(ctx, config.GTIN.ValueString())
	if err != nil {
		response.Diagnostics.AddError(errorSummary("look up the product", err))
		return
	}

	config.ID = types.StringValue(product.ID)
	config.NormalizedGTIN = types.StringValue(product.GTIN)
	config.ProductName = types.StringValue(product.ProductName)
	config.Brand = types.StringValue(product.Brand)
	config.Manufacturer = types.StringValue(product.Manufacturer)
	config.Description = types.StringValue(product.Description)
	config.CountryOfOrigin = types.StringValue(product.CountryOfOrigin)
	config.NetContent = types.StringValue(product.NetContent)
	config.ImageURL = types.StringValue(product.ImageURL)
	config.IsClaimed = types.BoolValue(product.IsClaimed)
	config.DataSource = types.StringValue(product.DataSource)
	config.ConfidenceScore = types.Float64Value(product.ConfidenceScore)
	config.GPCSegmentCode = types.StringValue(product.GPCSegmentCode)
	config.GPCFamilyCode = types.StringValue(product.GPCFamilyCode)
	config.GPCClassCode = types.StringValue(product.GPCClassCode)
	config.GPCBrickCode = types.StringValue(product.GPCBrickCode)
	config.Metadata = metadataToState(ctx, product.Metadata, &response.Diagnostics)

	if product.OwnerID == nil {
		config.OwnerID = types.StringNull()
	} else {
		config.OwnerID = types.StringValue(*product.OwnerID)
	}

	response.Diagnostics.Append(response.State.Set(ctx, &config)...)
}
