package provider

import (
	"context"
	"strings"
	"testing"

	fwdatasource "github.com/hashicorp/terraform-plugin-framework/datasource"
	fwprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
)

// resourceTypeNames returns the fully-qualified Terraform type name of every
// resource the provider registers.
func resourceTypeNames(t *testing.T) []string {
	t.Helper()

	ctx := context.Background()
	var names []string
	for _, factory := range New("test")().Resources(ctx) {
		response := &fwresource.MetadataResponse{}
		factory().Metadata(ctx, fwresource.MetadataRequest{ProviderTypeName: "closient"}, response)
		names = append(names, response.TypeName)
	}
	return names
}

// dataSourceTypeNames is the data-source twin of resourceTypeNames.
func dataSourceTypeNames(t *testing.T) []string {
	t.Helper()

	ctx := context.Background()
	var names []string
	for _, factory := range New("test")().DataSources(ctx) {
		response := &fwdatasource.MetadataResponse{}
		factory().Metadata(ctx, fwdatasource.MetadataRequest{ProviderTypeName: "closient"}, response)
		names = append(names, response.TypeName)
	}
	return names
}

// TestResourceTypeNamesArePermanentContract locks the published type names.
//
// A Terraform resource type name cannot be changed after publication without
// breaking every consumer's state file, so this test is deliberately a
// hardcoded list rather than anything derived: it must fail loudly on a
// rename, including an "obviously harmless" one.
func TestResourceTypeNamesArePermanentContract(t *testing.T) {
	t.Parallel()

	want := map[string]bool{
		"closient_organization": true,
		"closient_brand":        true,
		"closient_product":      true,
		"closient_product_lot":  true,
		"closient_product_link": true,
	}

	got := resourceTypeNames(t)
	if len(got) != len(want) {
		t.Fatalf("registered resources = %v, want exactly %d: %v", got, len(want), want)
	}
	for _, name := range got {
		if !want[name] {
			t.Errorf("unexpected resource type %q — adding one is fine, but it must be added to this list "+
				"deliberately, because the name is permanent once published", name)
		}
	}
}

func TestDataSourceTypeNamesArePermanentContract(t *testing.T) {
	t.Parallel()

	want := map[string]bool{
		"closient_organization": true,
		"closient_brand":        true,
		"closient_product":      true,
	}

	got := dataSourceTypeNames(t)
	if len(got) != len(want) {
		t.Fatalf("registered data sources = %v, want exactly %d: %v", got, len(want), want)
	}
	for _, name := range got {
		if !want[name] {
			t.Errorf("unexpected data source type %q — see the resource test for why this list is explicit", name)
		}
	}
}

// TestNoRetiredVocabularyInTypeNames guards the provider's naming.
//
// The provider was first specified before the rebrand, with `gtin1_*` resource
// names and "trade item" terminology throughout. Both are wrong, and both are
// unfixable after the first Registry publish. This is the mechanical check
// that neither comes back.
func TestNoRetiredVocabularyInTypeNames(t *testing.T) {
	t.Parallel()

	retired := []string{"gtin1", "trade_item", "tradeitem"}
	for _, name := range append(resourceTypeNames(t), dataSourceTypeNames(t)...) {
		lowered := strings.ToLower(name)
		for _, term := range retired {
			if strings.Contains(lowered, term) {
				t.Errorf("type name %q contains retired vocabulary %q — use closient_* and Product", name, term)
			}
		}
		if !strings.HasPrefix(name, "closient_") {
			t.Errorf("type name %q must carry the closient_ prefix", name)
		}
	}
}

// TestResourceSchemasAreValid runs the framework's own schema validator over
// every resource. It catches the class of mistakes that otherwise only surface
// as a runtime panic in a practitioner's terraform run: an attribute that is
// neither Required nor Optional nor Computed, a Required+Computed conflict, an
// invalid attribute name.
func TestResourceSchemasAreValid(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	for _, factory := range New("test")().Resources(ctx) {
		instance := factory()

		metadataResponse := &fwresource.MetadataResponse{}
		instance.Metadata(ctx, fwresource.MetadataRequest{ProviderTypeName: "closient"}, metadataResponse)

		t.Run(metadataResponse.TypeName, func(t *testing.T) {
			schemaResponse := &fwresource.SchemaResponse{}
			instance.Schema(ctx, fwresource.SchemaRequest{}, schemaResponse)
			if schemaResponse.Diagnostics.HasError() {
				t.Fatalf("Schema() returned diagnostics: %+v", schemaResponse.Diagnostics)
			}
			if diagnostics := schemaResponse.Schema.ValidateImplementation(ctx); diagnostics.HasError() {
				t.Fatalf("schema failed framework validation: %+v", diagnostics)
			}
		})
	}
}

func TestDataSourceSchemasAreValid(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	for _, factory := range New("test")().DataSources(ctx) {
		instance := factory()

		metadataResponse := &fwdatasource.MetadataResponse{}
		instance.Metadata(ctx, fwdatasource.MetadataRequest{ProviderTypeName: "closient"}, metadataResponse)

		t.Run(metadataResponse.TypeName, func(t *testing.T) {
			schemaResponse := &fwdatasource.SchemaResponse{}
			instance.Schema(ctx, fwdatasource.SchemaRequest{}, schemaResponse)
			if schemaResponse.Diagnostics.HasError() {
				t.Fatalf("Schema() returned diagnostics: %+v", schemaResponse.Diagnostics)
			}
			if diagnostics := schemaResponse.Schema.ValidateImplementation(ctx); diagnostics.HasError() {
				t.Fatalf("schema failed framework validation: %+v", diagnostics)
			}
		})
	}
}

func TestProviderSchemaIsValid(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	response := &fwprovider.SchemaResponse{}
	New("test")().Schema(ctx, fwprovider.SchemaRequest{}, response)
	if response.Diagnostics.HasError() {
		t.Fatalf("Schema() returned diagnostics: %+v", response.Diagnostics)
	}
	if diagnostics := response.Schema.ValidateImplementation(ctx); diagnostics.HasError() {
		t.Fatalf("provider schema failed framework validation: %+v", diagnostics)
	}
}

// TestAPIKeyAttributeIsSensitive guards against the API key leaking into
// Terraform plan output, state diffs and CI logs.
func TestAPIKeyAttributeIsSensitive(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	response := &fwprovider.SchemaResponse{}
	New("test")().Schema(ctx, fwprovider.SchemaRequest{}, response)

	attribute, ok := response.Schema.Attributes["api_key"]
	if !ok {
		t.Fatal("provider schema has no api_key attribute")
	}
	if !attribute.IsSensitive() {
		t.Fatal("api_key must be marked Sensitive so it is redacted from plan output and logs")
	}
}

// TestOrganizationFoundingKeyIsSensitive guards the founding key the
// organization resource keeps in state against leaking into plan output.
func TestOrganizationFoundingKeyIsSensitive(t *testing.T) {
	t.Parallel()

	response := &fwresource.SchemaResponse{}
	NewOrganizationResource().Schema(context.Background(), fwresource.SchemaRequest{}, response)

	attribute, ok := response.Schema.Attributes["api_key"]
	if !ok {
		t.Fatal("closient_organization schema has no api_key attribute")
	}
	if !attribute.IsSensitive() || !attribute.IsComputed() || attribute.IsOptional() {
		t.Fatal("closient_organization api_key must be Computed and Sensitive, never set from config")
	}
}

// TestProductLinkScopeIDTakesTheServerValue pins scope_id as Computed: the API
// answers an ORGANIZATION rule left without one with the organization's ID,
// and an attribute that is only Optional makes that "inconsistent result after
// apply" (found by the acceptance suite).
func TestProductLinkScopeIDTakesTheServerValue(t *testing.T) {
	t.Parallel()

	response := &fwresource.SchemaResponse{}
	NewProductLinkResource().Schema(context.Background(), fwresource.SchemaRequest{}, response)

	attribute := response.Schema.Attributes["scope_id"]
	if attribute == nil || !attribute.IsOptional() || !attribute.IsComputed() {
		t.Fatal("closient_product_link scope_id must be Optional and Computed")
	}
}

// TestProviderMetadataTypeName pins the provider's own name, which the
// Registry address in main.go must match.
func TestProviderMetadataTypeName(t *testing.T) {
	t.Parallel()

	response := &fwprovider.MetadataResponse{}
	New("1.2.3")().Metadata(context.Background(), fwprovider.MetadataRequest{}, response)

	if response.TypeName != "closient" {
		t.Fatalf("provider TypeName = %q, want closient", response.TypeName)
	}
	if response.Version != "1.2.3" {
		t.Fatalf("provider Version = %q, want the build-stamped version", response.Version)
	}
}
