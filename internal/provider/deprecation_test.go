package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/closient/terraform-provider-closient/internal/client"
)

// callingResource is a resource whose Read hits the API once.
type callingResource struct {
	resource.Resource
	client *client.Client
}

func (r *callingResource) Configure(_ context.Context, request resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	r.client, _ = request.ProviderData.(*client.Client)
}

func (r *callingResource) Read(ctx context.Context, _ resource.ReadRequest, response *resource.ReadResponse) {
	// ListBrands-style call: any client method goes through do().
	if _, err := r.client.GetOrganization(ctx, "x"); err != nil {
		response.Diagnostics.AddError("failed", err.Error())
	}
}

func TestResourceWrapperSurfacesDeprecationAsWarning(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Deprecation", "@1798761600")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	apiClient, err := client.New(server.URL, "csb_test_key")
	if err != nil {
		t.Fatal(err)
	}

	wrapped := withDeprecationWarnings(func() resource.Resource { return &callingResource{} })()
	wrapped.(resource.ResourceWithConfigure).Configure(context.Background(),
		resource.ConfigureRequest{ProviderData: apiClient}, &resource.ConfigureResponse{})

	var first, second resource.ReadResponse
	wrapped.Read(context.Background(), resource.ReadRequest{}, &first)
	wrapped.Read(context.Background(), resource.ReadRequest{}, &second)

	assertWarnings(t, first.Diagnostics, 1)
	assertWarnings(t, second.Diagnostics, 0) // warn once per client
}

func assertWarnings(t *testing.T, diagnostics diag.Diagnostics, want int) {
	t.Helper()
	if diagnostics.ErrorsCount() != 0 {
		t.Fatalf("unexpected errors: %v", diagnostics)
	}
	if got := diagnostics.WarningsCount(); got != want {
		t.Fatalf("warnings = %d, want %d: %v", got, want, diagnostics)
	}
}

func TestAllRegisteredResourcesAndDataSourcesAreWrapped(t *testing.T) {
	p := &closientProvider{version: "test"}
	for _, factory := range p.Resources(context.Background()) {
		if _, ok := factory().(*deprecationResource); !ok {
			t.Fatalf("resource %T is not wrapped with deprecation warnings", factory())
		}
	}
	for _, factory := range p.DataSources(context.Background()) {
		if _, ok := factory().(*deprecationDataSource); !ok {
			t.Fatalf("data source %T is not wrapped with deprecation warnings", factory())
		}
	}
}
