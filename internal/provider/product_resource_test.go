package provider

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	fwschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/closient/terraform-provider-closient/internal/client"
)

// productClaimedJSON is a ProductOut body for a GTIN this organization owns.
const productClaimedJSON = `{
	"id":"prod1","gtin":"09520000123451","product_name":"Organic Oats","brand":"Fernhollow (Demo)",
	"manufacturer":"","description":"","image_url":"","country_of_origin":"US","net_content":"340g",
	"is_claimed":true,"owner_id":"org1","data_source":"crowd_sourced","confidence_score":0.9,
	"field_confidence":{},"date_label_compliance":{},
	"gpc_segment_code":"","gpc_family_code":"","gpc_class_code":"","gpc_brick_code":""
}`

// productUnclaimedJSON is the same GTIN after the claim was released. Note it
// is a 200, not a 404: the catalog row survives an unclaim.
const productUnclaimedJSON = `{
	"id":"prod1","gtin":"09520000123451","product_name":"Organic Oats","brand":"",
	"manufacturer":"","description":"","image_url":"","country_of_origin":"US","net_content":"340g",
	"is_claimed":false,"owner_id":null,"data_source":"crowd_sourced","confidence_score":0.9,
	"field_confidence":{},"date_label_compliance":{},
	"gpc_segment_code":"","gpc_family_code":"","gpc_class_code":"","gpc_brick_code":""
}`

// newProductResource wires a productResource to an httptest server.
func newProductResource(t *testing.T, handler http.Handler) (*productResource, fwschema.Schema) {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	apiClient, err := client.New(server.URL, "csb_test_key")
	if err != nil {
		t.Fatalf("client.New() returned an unexpected error: %v", err)
	}

	instance := &productResource{client: apiClient}
	schemaResponse := &resource.SchemaResponse{}
	instance.Schema(context.Background(), resource.SchemaRequest{}, schemaResponse)
	if schemaResponse.Diagnostics.HasError() {
		t.Fatalf("Schema() returned diagnostics: %+v", schemaResponse.Diagnostics)
	}
	return instance, schemaResponse.Schema
}

// nullState returns a state where every attribute of the schema is null,
// matching what the framework hands a resource before it writes anything.
func nullState(ctx context.Context, schema fwschema.Schema) tfsdk.State {
	return tfsdk.State{
		Raw:    tftypes.NewValue(schema.Type().TerraformType(ctx), nil),
		Schema: schema,
	}
}

// TestProductReadTreatsAnUnclaimedGTINAsGone pins the semantic that makes
// closient_product behave like a Terraform resource at all.
//
// `terraform destroy` on a product unclaims it; the catalog row survives and
// GET keeps returning 200. Without this check, refresh after a destroy would
// happily re-read the still-present row, and `terraform plan` would report "no
// changes" for a resource whose claim had in fact been released.
func TestProductReadTreatsAnUnclaimedGTINAsGone(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	instance, schema := newProductResource(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, productUnclaimedJSON)
	}))

	state := nullState(ctx, schema)
	if diagnostics := state.SetAttribute(ctx, path.Root("gtin"), "09520000123451"); diagnostics.HasError() {
		t.Fatalf("seeding state produced diagnostics: %+v", diagnostics)
	}

	response := &resource.ReadResponse{State: state}
	instance.Read(ctx, resource.ReadRequest{State: state}, response)

	if response.Diagnostics.HasError() {
		t.Fatalf("Read() returned diagnostics: %+v", response.Diagnostics)
	}
	if !response.State.Raw.IsNull() {
		t.Fatal("Read() kept an unclaimed product in state; it must be removed so the next plan proposes " +
			"re-claiming it")
	}
}

func TestProductReadKeepsAClaimedGTIN(t *testing.T) {
	t.Parallel()

	// The mirror of the test above: the "remove from state" branch must not
	// fire for a product that is still claimed, or every refresh would drop
	// the resource and propose recreating it.
	ctx := context.Background()
	instance, schema := newProductResource(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, productClaimedJSON)
	}))

	state := nullState(ctx, schema)
	if diagnostics := state.SetAttribute(ctx, path.Root("gtin"), "09520000123451"); diagnostics.HasError() {
		t.Fatalf("seeding state produced diagnostics: %+v", diagnostics)
	}

	response := &resource.ReadResponse{State: state}
	instance.Read(ctx, resource.ReadRequest{State: state}, response)

	if response.Diagnostics.HasError() {
		t.Fatalf("Read() returned diagnostics: %+v", response.Diagnostics)
	}
	if response.State.Raw.IsNull() {
		t.Fatal("Read() removed a still-claimed product from state")
	}

	var got productModel
	if diagnostics := response.State.Get(ctx, &got); diagnostics.HasError() {
		t.Fatalf("reading back state produced diagnostics: %+v", diagnostics)
	}
	if got.ProductName.ValueString() != "Organic Oats" {
		t.Errorf("product_name = %q, want Organic Oats", got.ProductName.ValueString())
	}
	if got.NormalizedGTIN.ValueString() != "09520000123451" {
		t.Errorf("normalized_gtin = %q, want the GTIN-14 the API returned", got.NormalizedGTIN.ValueString())
	}
	// organization_id was null in state (the import case); Read must recover
	// it from owner_id rather than leaving the attribute unknown.
	if got.OrganizationID.ValueString() != "org1" {
		t.Errorf("organization_id = %q, want it recovered from owner_id", got.OrganizationID.ValueString())
	}
}

// TestProductReadDropsA404 covers the ordinary "deleted outside Terraform"
// path, distinct from the unclaimed-but-present path above.
func TestProductReadDropsA404(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	instance, schema := newProductResource(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"detail":"Product not found"}`)
	}))

	state := nullState(ctx, schema)
	_ = state.SetAttribute(ctx, path.Root("gtin"), "09520000123451")

	response := &resource.ReadResponse{State: state}
	instance.Read(ctx, resource.ReadRequest{State: state}, response)

	if response.Diagnostics.HasError() {
		t.Fatalf("Read() returned diagnostics for a 404; it should quietly drop the resource: %+v",
			response.Diagnostics)
	}
	if !response.State.Raw.IsNull() {
		t.Fatal("Read() kept a 404'd product in state")
	}
}

// TestProductReadSurfacesAServerError is the guard on the opposite mistake:
// a 500 must NOT be treated as "gone". Silently dropping a managed resource
// because the API had a bad minute would make the next apply try to recreate
// something that already exists.
func TestProductReadSurfacesAServerError(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	instance, schema := newProductResource(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"detail":"upstream unavailable"}`)
	}))

	state := nullState(ctx, schema)
	_ = state.SetAttribute(ctx, path.Root("gtin"), "09520000123451")

	response := &resource.ReadResponse{State: state}
	instance.Read(ctx, resource.ReadRequest{State: state}, response)

	if !response.Diagnostics.HasError() {
		t.Fatal("Read() swallowed a 500; a server error must fail the refresh, not silently drop the resource")
	}
}

// TestProductCreateFallsBackToClaimOnConflict exercises the documented
// recovery path: "If the GTIN already exists, returns 409 — use POST
// /products/{gtin}/claim instead."
//
// This is the common case for a customer adopting the provider against a
// catalog that already has their GTINs in it.
func TestProductCreateFallsBackToClaimOnConflict(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	var calls []string
	instance, schema := newProductResource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/products/api/v1/products":
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"detail":"GTIN already exists"}`)
		default:
			_, _ = io.WriteString(w, productClaimedJSON)
		}
	}))

	plan := tfsdk.Plan{
		Raw:    tftypes.NewValue(schema.Type().TerraformType(ctx), nil),
		Schema: schema,
	}
	if diagnostics := plan.SetAttribute(ctx, path.Root("gtin"), "09520000123451"); diagnostics.HasError() {
		t.Fatalf("seeding the plan produced diagnostics: %+v", diagnostics)
	}
	if diagnostics := plan.SetAttribute(ctx, path.Root("organization_id"), "org1"); diagnostics.HasError() {
		t.Fatalf("seeding the plan produced diagnostics: %+v", diagnostics)
	}

	response := &resource.CreateResponse{State: nullState(ctx, schema)}
	instance.Create(ctx, resource.CreateRequest{Plan: plan}, response)

	if response.Diagnostics.HasError() {
		t.Fatalf("Create() returned diagnostics: %+v", response.Diagnostics)
	}

	var sawClaim bool
	for _, call := range calls {
		if call == "POST /products/api/v1/products/09520000123451/claim" {
			sawClaim = true
		}
	}
	if !sawClaim {
		t.Fatalf("calls = %v, want a fallback POST to the claim endpoint after the 409", calls)
	}

	var got productModel
	if diagnostics := response.State.Get(ctx, &got); diagnostics.HasError() {
		t.Fatalf("reading back state produced diagnostics: %+v", diagnostics)
	}
	if got.ID.ValueString() != "prod1" {
		t.Errorf("id = %q, want prod1 from the claimed record", got.ID.ValueString())
	}
}

// TestProductCreateSurfacesANonConflictFailure keeps the fallback narrow: only
// a 409 means "already exists". A 422 (bad GTIN) or 403 (wrong role) must fail
// the apply rather than be retried as a claim.
func TestProductCreateSurfacesANonConflictFailure(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	var claimAttempted bool
	instance, schema := newProductResource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/products/api/v1/products/1/claim" {
			claimAttempted = true
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"detail":[{"loc":["body","payload","gtin"],"msg":"invalid GTIN check digit"}]}`)
	}))

	plan := tfsdk.Plan{Raw: tftypes.NewValue(schema.Type().TerraformType(ctx), nil), Schema: schema}
	_ = plan.SetAttribute(ctx, path.Root("gtin"), "1")

	response := &resource.CreateResponse{State: nullState(ctx, schema)}
	instance.Create(ctx, resource.CreateRequest{Plan: plan}, response)

	if !response.Diagnostics.HasError() {
		t.Fatal("Create() succeeded on a 422; a validation failure must surface, not be retried as a claim")
	}
	if claimAttempted {
		t.Fatal("Create() attempted the claim fallback for a non-409 failure")
	}
}
