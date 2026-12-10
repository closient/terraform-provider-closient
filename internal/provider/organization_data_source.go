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
	_ datasource.DataSource                     = (*organizationDataSource)(nil)
	_ datasource.DataSourceWithConfigure        = (*organizationDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*organizationDataSource)(nil)
)

// NewOrganizationDataSource registers the `closient_organization` data source.
func NewOrganizationDataSource() datasource.DataSource { return &organizationDataSource{} }

// organizationDataSourceModel is organizationModel without `api_key`: only
// the resource that creates an organization ever holds its founding key.
type organizationDataSourceModel struct {
	ID       types.String `tfsdk:"id"`
	Name     types.String `tfsdk:"name"`
	Country  types.String `tfsdk:"country"`
	IsBrand  types.Bool   `tfsdk:"is_brand"`
	Metadata types.Map    `tfsdk:"metadata"`
}

type organizationDataSource struct {
	client *client.Client
}

func (d *organizationDataSource) Metadata(_ context.Context, request datasource.MetadataRequest, response *datasource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_organization"
}

func (d *organizationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, response *datasource.SchemaResponse) {
	response.Schema = schema.Schema{
		MarkdownDescription: "Look up an existing Closient organization by ID or by name. Use it to reference an " +
			"organization that was created outside Terraform without importing it.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Organization identifier. Exactly one of `id` or `name` must be set.",
				Optional:            true,
				Computed:            true,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Organization name, matched case-insensitively against the organizations " +
					"this API key can see, which is its own organization only. Exactly one of `id` or `name` must be set.",
				Optional: true,
				Computed: true,
			},
			"country": schema.StringAttribute{
				MarkdownDescription: "ISO 3166-1 alpha-2 country code.",
				Computed:            true,
			},
			"is_brand": schema.BoolAttribute{
				MarkdownDescription: "Whether the organization is a brand owner.",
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

// ConfigValidators enforces the exactly-one-lookup-key rule in the framework
// rather than in Read, so a bad config fails at plan time with the attribute
// paths highlighted instead of at apply time with a generic message.
func (d *organizationDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *organizationDataSource) Configure(_ context.Context, request datasource.ConfigureRequest, response *datasource.ConfigureResponse) {
	d.client = clientFromDataSourceConfigure(request, response)
}

func (d *organizationDataSource) Read(ctx context.Context, request datasource.ReadRequest, response *datasource.ReadResponse) {
	var config organizationDataSourceModel
	response.Diagnostics.Append(request.Config.Get(ctx, &config)...)
	if response.Diagnostics.HasError() {
		return
	}

	var (
		organization *client.Organization
		err          error
	)
	if !config.ID.IsNull() {
		organization, err = d.client.GetOrganization(ctx, config.ID.ValueString())
	} else {
		organization, err = d.client.FindOrganizationByName(ctx, config.Name.ValueString())
	}
	if err != nil {
		response.Diagnostics.AddError(errorSummary("look up the organization", err))
		return
	}

	config.ID = types.StringValue(organization.ID)
	config.Name = types.StringValue(organization.Name)
	config.Country = types.StringValue(organization.Country)
	config.IsBrand = types.BoolValue(organization.IsBrand)
	config.Metadata = metadataToState(ctx, organization.Metadata, &response.Diagnostics)

	response.Diagnostics.Append(response.State.Set(ctx, &config)...)
}
