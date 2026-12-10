package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/closient/terraform-provider-closient/internal/client"
)

var (
	_ datasource.DataSource                     = (*brandDataSource)(nil)
	_ datasource.DataSourceWithConfigure        = (*brandDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*brandDataSource)(nil)
)

// NewBrandDataSource registers the `closient_brand` data source.
func NewBrandDataSource() datasource.DataSource { return &brandDataSource{} }

type brandDataSource struct {
	client *client.Client
}

// brandDataSourceModel deliberately does not reuse brandModel: the data source
// has no `organization_id` in its output (the read endpoint does not return
// one) and treats it purely as a lookup filter.
type brandDataSourceModel struct {
	ID             types.String `tfsdk:"id"`
	OrganizationID types.String `tfsdk:"organization_id"`
	Name           types.String `tfsdk:"name"`
	Website        types.String `tfsdk:"website"`
	Description    types.String `tfsdk:"description"`
	LogoURL        types.String `tfsdk:"logo_url"`
	HasSocialLinks types.Bool   `tfsdk:"has_social_links"`
	Created        types.String `tfsdk:"created"`
	Instagram      types.String `tfsdk:"instagram"`
	Facebook       types.String `tfsdk:"facebook"`
	Twitter        types.String `tfsdk:"twitter"`
	LinkedIn       types.String `tfsdk:"linkedin"`
	YouTube        types.String `tfsdk:"youtube"`
	TikTok         types.String `tfsdk:"tiktok"`
	Pinterest      types.String `tfsdk:"pinterest"`
	Threads        types.String `tfsdk:"threads"`
	Metadata       types.Map    `tfsdk:"metadata"`
}

func (d *brandDataSource) Metadata(_ context.Context, request datasource.MetadataRequest, response *datasource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_brand"
}

func computedString(description string) schema.StringAttribute {
	return schema.StringAttribute{MarkdownDescription: description, Computed: true}
}

func (d *brandDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, response *datasource.SchemaResponse) {
	response.Schema = schema.Schema{
		MarkdownDescription: "Look up an existing brand by ID, or by name within an organization.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Brand identifier. Exactly one of `id` or `name` must be set.",
				Optional:            true,
				Computed:            true,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Brand name, matched case-insensitively. Exactly one of `id` or `name` must " +
					"be set.",
				Optional: true,
				Computed: true,
			},
			"organization_id": schema.StringAttribute{
				MarkdownDescription: "Restrict a `name` lookup to one organization. Recommended, since brand names are not " +
					"globally unique.",
				Optional: true,
			},
			"website":          computedString("Brand website URL."),
			"description":      computedString("Brand description."),
			"logo_url":         computedString("URL of the brand logo image."),
			"created":          computedString("RFC 3339 timestamp of when the brand was created."),
			"instagram":        computedString("Instagram profile URL or handle."),
			"facebook":         computedString("Facebook profile URL or handle."),
			"twitter":          computedString("X (Twitter) profile URL or handle."),
			"linkedin":         computedString("LinkedIn profile URL or handle."),
			"youtube":          computedString("YouTube profile URL or handle."),
			"tiktok":           computedString("TikTok profile URL or handle."),
			"pinterest":        computedString("Pinterest profile URL or handle."),
			"threads":          computedString("Threads profile URL or handle."),
			"has_social_links": schema.BoolAttribute{MarkdownDescription: "Whether any social link is set.", Computed: true},
			"metadata": schema.MapAttribute{
				MarkdownDescription: "Developer-attached key/value data.",
				Computed:            true,
				ElementType:         types.StringType,
			},
		},
	}
}

func (d *brandDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *brandDataSource) Configure(_ context.Context, request datasource.ConfigureRequest, response *datasource.ConfigureResponse) {
	d.client = clientFromDataSourceConfigure(request, response)
}

func (d *brandDataSource) Read(ctx context.Context, request datasource.ReadRequest, response *datasource.ReadResponse) {
	var config brandDataSourceModel
	response.Diagnostics.Append(request.Config.Get(ctx, &config)...)
	if response.Diagnostics.HasError() {
		return
	}

	var (
		brand *client.Brand
		err   error
	)
	if !config.ID.IsNull() {
		brand, err = d.client.GetBrand(ctx, config.ID.ValueString())
	} else {
		brand, err = d.client.FindBrandByName(ctx, config.OrganizationID.ValueString(), config.Name.ValueString())
	}
	if err != nil {
		response.Diagnostics.AddError(errorSummary("look up the brand", err))
		return
	}

	config.ID = types.StringValue(brand.ID)
	config.Name = types.StringValue(brand.Name)
	config.Website = types.StringValue(brand.Website)
	config.Description = types.StringValue(brand.Description)
	config.HasSocialLinks = types.BoolValue(brand.HasSocialLinks)
	config.Created = types.StringValue(brand.Created)
	config.Instagram = types.StringValue(brand.Instagram)
	config.Facebook = types.StringValue(brand.Facebook)
	config.Twitter = types.StringValue(brand.Twitter)
	config.LinkedIn = types.StringValue(brand.LinkedIn)
	config.YouTube = types.StringValue(brand.YouTube)
	config.TikTok = types.StringValue(brand.TikTok)
	config.Pinterest = types.StringValue(brand.Pinterest)
	config.Threads = types.StringValue(brand.Threads)
	config.Metadata = metadataToState(ctx, brand.Metadata, &response.Diagnostics)

	if brand.LogoURL == nil {
		config.LogoURL = types.StringNull()
	} else {
		config.LogoURL = types.StringValue(*brand.LogoURL)
	}

	response.Diagnostics.Append(response.State.Set(ctx, &config)...)
}
