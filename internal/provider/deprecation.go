package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/closient/terraform-provider-closient/internal/client"
)

// The client collects deprecation and sunset notices (internal/client/
// deprecation.go). tflog alone is invisible unless TF_LOG is set, so every
// resource and data source is wrapped once, here, to append the pending
// notices to the operation's diagnostics as warnings. That keeps the surfacing
// in a single place instead of in every CRUD method.

// appendDeprecationWarnings drains the client's pending notices into
// diagnostics as warnings. It is a no-op for a nil client.
func appendDeprecationWarnings(apiClient *client.Client, diagnostics *diag.Diagnostics) {
	if apiClient == nil {
		return
	}
	for _, notice := range apiClient.TakeNotices() {
		diagnostics.AddWarning(notice.Summary(), notice.Detail())
	}
}

// withDeprecationWarnings wraps a resource factory.
func withDeprecationWarnings(factory func() resource.Resource) func() resource.Resource {
	return func() resource.Resource { return &deprecationResource{inner: factory()} }
}

// withDataSourceDeprecationWarnings wraps a data source factory.
func withDataSourceDeprecationWarnings(factory func() datasource.DataSource) func() datasource.DataSource {
	return func() datasource.DataSource { return &deprecationDataSource{inner: factory()} }
}

type deprecationResource struct {
	inner resource.Resource
	// client is captured at Configure time from the same provider data the
	// inner resource receives.
	client *client.Client
}

var (
	_ resource.Resource                = (*deprecationResource)(nil)
	_ resource.ResourceWithConfigure   = (*deprecationResource)(nil)
	_ resource.ResourceWithImportState = (*deprecationResource)(nil)
)

func (r *deprecationResource) Metadata(ctx context.Context, request resource.MetadataRequest, response *resource.MetadataResponse) {
	r.inner.Metadata(ctx, request, response)
}

func (r *deprecationResource) Schema(ctx context.Context, request resource.SchemaRequest, response *resource.SchemaResponse) {
	r.inner.Schema(ctx, request, response)
}

func (r *deprecationResource) Configure(ctx context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	if apiClient, ok := request.ProviderData.(*client.Client); ok {
		r.client = apiClient
	}
	if configurable, ok := r.inner.(resource.ResourceWithConfigure); ok {
		configurable.Configure(ctx, request, response)
	}
}

func (r *deprecationResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	r.inner.Create(ctx, request, response)
	appendDeprecationWarnings(r.client, &response.Diagnostics)
}

func (r *deprecationResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	r.inner.Read(ctx, request, response)
	appendDeprecationWarnings(r.client, &response.Diagnostics)
}

func (r *deprecationResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	r.inner.Update(ctx, request, response)
	appendDeprecationWarnings(r.client, &response.Diagnostics)
}

func (r *deprecationResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	r.inner.Delete(ctx, request, response)
	appendDeprecationWarnings(r.client, &response.Diagnostics)
}

func (r *deprecationResource) ImportState(ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse) {
	importer, ok := r.inner.(resource.ResourceWithImportState)
	if !ok {
		response.Diagnostics.AddError("Import not supported",
			fmt.Sprintf("%T does not support import. This is a bug in the provider — please report it.", r.inner))
		return
	}
	importer.ImportState(ctx, request, response)
	appendDeprecationWarnings(r.client, &response.Diagnostics)
}

type deprecationDataSource struct {
	inner  datasource.DataSource
	client *client.Client
}

var (
	_ datasource.DataSource                     = (*deprecationDataSource)(nil)
	_ datasource.DataSourceWithConfigure        = (*deprecationDataSource)(nil)
	_ datasource.DataSourceWithConfigValidators = (*deprecationDataSource)(nil)
)

func (d *deprecationDataSource) Metadata(ctx context.Context, request datasource.MetadataRequest, response *datasource.MetadataResponse) {
	d.inner.Metadata(ctx, request, response)
}

func (d *deprecationDataSource) Schema(ctx context.Context, request datasource.SchemaRequest, response *datasource.SchemaResponse) {
	d.inner.Schema(ctx, request, response)
}

func (d *deprecationDataSource) Configure(ctx context.Context, request datasource.ConfigureRequest, response *datasource.ConfigureResponse) {
	if apiClient, ok := request.ProviderData.(*client.Client); ok {
		d.client = apiClient
	}
	if configurable, ok := d.inner.(datasource.DataSourceWithConfigure); ok {
		configurable.Configure(ctx, request, response)
	}
}

func (d *deprecationDataSource) ConfigValidators(ctx context.Context) []datasource.ConfigValidator {
	if validating, ok := d.inner.(datasource.DataSourceWithConfigValidators); ok {
		return validating.ConfigValidators(ctx)
	}
	return nil
}

func (d *deprecationDataSource) Read(ctx context.Context, request datasource.ReadRequest, response *datasource.ReadResponse) {
	d.inner.Read(ctx, request, response)
	appendDeprecationWarnings(d.client, &response.Diagnostics)
}
