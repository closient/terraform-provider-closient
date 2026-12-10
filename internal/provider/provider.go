// Package provider implements the `closient` Terraform provider on the
// HashiCorp Terraform Plugin Framework.
//
// Resource type names are permanent public contract: once a version is
// published to the Terraform Registry, renaming a resource type breaks every
// consumer's state file. They are `closient_*` and use "Product" — never the
// pre-rebrand `gtin1_*` or "trade item" vocabulary.
package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/closient/terraform-provider-closient/internal/client"
)

// Environment variables that back the provider's configuration block.
const (
	apiKeyEnvVar  = "CLOSIENT_API_KEY"
	baseURLEnvVar = "CLOSIENT_BASE_URL"
)

// Ensure the implementation satisfies the framework interfaces.
var _ provider.Provider = (*closientProvider)(nil)

type closientProvider struct {
	// version is stamped at build time and reported to the API in the
	// User-Agent so server-side telemetry can tell provider traffic apart
	// from other API consumers.
	version string
}

// New returns a provider factory for the given build version.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &closientProvider{version: version}
	}
}

type providerModel struct {
	APIKey  types.String `tfsdk:"api_key"`
	BaseURL types.String `tfsdk:"base_url"`
}

func (p *closientProvider) Metadata(_ context.Context, _ provider.MetadataRequest, response *provider.MetadataResponse) {
	response.TypeName = "closient"
	response.Version = p.version
}

func (p *closientProvider) Schema(_ context.Context, _ provider.SchemaRequest, response *provider.SchemaResponse) {
	response.Schema = schema.Schema{
		MarkdownDescription: "Manage a Closient product-identity catalog — organizations, brands, and products — as " +
			"infrastructure as code.",
		Attributes: map[string]schema.Attribute{
			"api_key": schema.StringAttribute{
				MarkdownDescription: "Closient API key, in `csb_<body>_<checksum>` form. Sent as the `X-API-Key` " +
					"header on every request. May also be supplied via the `" + apiKeyEnvVar + "` environment " +
					"variable, which is the recommended way to keep it out of version control.",
				Optional:  true,
				Sensitive: true,
			},
			"base_url": schema.StringAttribute{
				MarkdownDescription: "Base URL of the Closient deployment to talk to. Defaults to `" +
					client.DefaultBaseURL + "`. May also be supplied via the `" + baseURLEnvVar + "` environment " +
					"variable. Point this at a non-production deployment to test a configuration.",
				Optional: true,
			},
		},
	}
}

func (p *closientProvider) Configure(ctx context.Context, request provider.ConfigureRequest, response *provider.ConfigureResponse) {
	var config providerModel
	response.Diagnostics.Append(request.Config.Get(ctx, &config)...)
	if response.Diagnostics.HasError() {
		return
	}

	// An unknown value here means the API key comes from another resource's
	// not-yet-applied output. That cannot be resolved at configure time, so
	// say exactly that instead of failing later with a confusing 401.
	if config.APIKey.IsUnknown() {
		response.Diagnostics.AddAttributeError(
			path.Root("api_key"),
			"Unknown Closient API key",
			"The provider cannot be configured because api_key is not known until apply. Either set it to a "+
				"literal value, or supply it through the "+apiKeyEnvVar+" environment variable.",
		)
		return
	}
	if config.BaseURL.IsUnknown() {
		response.Diagnostics.AddAttributeError(
			path.Root("base_url"),
			"Unknown Closient base URL",
			"The provider cannot be configured because base_url is not known until apply. Either set it to a "+
				"literal value, or supply it through the "+baseURLEnvVar+" environment variable.",
		)
		return
	}

	// Explicit configuration wins over the environment, which is the
	// convention every HashiCorp-maintained provider follows.
	apiKey := os.Getenv(apiKeyEnvVar)
	if !config.APIKey.IsNull() {
		apiKey = config.APIKey.ValueString()
	}
	baseURL := os.Getenv(baseURLEnvVar)
	if !config.BaseURL.IsNull() {
		baseURL = config.BaseURL.ValueString()
	}

	if apiKey == "" {
		response.Diagnostics.AddAttributeError(
			path.Root("api_key"),
			"Missing Closient API key",
			"The provider requires an API key. Set the api_key argument in the provider block, or export "+
				apiKeyEnvVar+". Create a key under Organization settings → API keys, or via "+
				"POST /account/api/v1/organizations/{organization_id}/api-keys.",
		)
		return
	}

	apiClient, err := client.New(baseURL, apiKey, client.WithUserAgent("terraform-provider-closient/"+p.version))
	if err != nil {
		response.Diagnostics.AddError("Unable to create Closient API client", err.Error())
		return
	}

	tflog.Debug(ctx, "configured Closient API client", map[string]any{"base_url": apiClient.BaseURL()})

	response.DataSourceData = apiClient
	response.ResourceData = apiClient
}

func (p *closientProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		withDeprecationWarnings(NewOrganizationResource),
		withDeprecationWarnings(NewBrandResource),
		withDeprecationWarnings(NewProductResource),
		withDeprecationWarnings(NewProductLotResource),
		withDeprecationWarnings(NewProductLinkResource),
	}
}

func (p *closientProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		withDataSourceDeprecationWarnings(NewOrganizationDataSource),
		withDataSourceDeprecationWarnings(NewBrandDataSource),
		withDataSourceDeprecationWarnings(NewProductDataSource),
	}
}

// clientFromResourceConfigure unwraps the *client.Client the provider stashed
// on ResourceData, reporting the framework's standard diagnostic if the type
// is wrong (which only happens on a provider-internal bug).
func clientFromResourceConfigure(request resource.ConfigureRequest, response *resource.ConfigureResponse) *client.Client {
	if request.ProviderData == nil {
		// Normal during early framework lifecycle calls — not an error.
		return nil
	}
	apiClient, ok := request.ProviderData.(*client.Client)
	if !ok {
		response.Diagnostics.AddError(
			"Unexpected resource configure type",
			"Expected *client.Client. This is a bug in the provider — please report it.",
		)
		return nil
	}
	return apiClient
}

// clientFromDataSourceConfigure is the data-source twin of the above.
func clientFromDataSourceConfigure(request datasource.ConfigureRequest, response *datasource.ConfigureResponse) *client.Client {
	if request.ProviderData == nil {
		return nil
	}
	apiClient, ok := request.ProviderData.(*client.Client)
	if !ok {
		response.Diagnostics.AddError(
			"Unexpected data source configure type",
			"Expected *client.Client. This is a bug in the provider — please report it.",
		)
		return nil
	}
	return apiClient
}
