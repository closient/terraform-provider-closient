package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// importResponseFor builds the null-filled ImportStateResponse the framework
// hands a resource at import time.
//
// Constructing tfsdk.State with only a Schema leaves Raw at its zero value,
// and every subsequent write then fails with "value missing type" — a fixture
// bug that looks exactly like a provider bug.
func importResponseFor(ctx context.Context, t *testing.T, target resource.Resource) *resource.ImportStateResponse {
	t.Helper()

	schemaResponse := &resource.SchemaResponse{}
	target.Schema(ctx, resource.SchemaRequest{}, schemaResponse)
	if schemaResponse.Diagnostics.HasError() {
		t.Fatalf("Schema() returned diagnostics: %+v", schemaResponse.Diagnostics)
	}

	return &resource.ImportStateResponse{
		State: tfsdk.State{
			Raw:    tftypes.NewValue(schemaResponse.Schema.Type().TerraformType(ctx), nil),
			Schema: schemaResponse.Schema,
		},
	}
}

func TestClearableStringDistinguishesUnsetFromRemoved(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		planned types.String
		prior   types.String
		want    *string
	}{
		"set in config": {
			planned: types.StringValue("https://example.com"),
			prior:   types.StringNull(),
			want:    pointerTo("https://example.com"),
		},
		"never set": {
			planned: types.StringNull(),
			prior:   types.StringNull(),
			want:    nil, // omitted from the payload; the API leaves it alone
		},
		"removed from config": {
			planned: types.StringNull(),
			prior:   types.StringValue("https://example.com"),
			want:    pointerTo(""), // "" is what actually clears it server-side
		},
		"changed": {
			planned: types.StringValue("https://new.example.com"),
			prior:   types.StringValue("https://old.example.com"),
			want:    pointerTo("https://new.example.com"),
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got := clearableString(test.planned, test.prior)
			switch {
			case test.want == nil && got != nil:
				t.Fatalf("got %q, want nil (field must be omitted so the API leaves it unchanged)", *got)
			case test.want != nil && got == nil:
				t.Fatalf("got nil, want %q", *test.want)
			case test.want != nil && *got != *test.want:
				t.Fatalf("got %q, want %q", *got, *test.want)
			}
		})
	}
}

func TestOptionalStringKeepsNullRatherThanEmptyString(t *testing.T) {
	t.Parallel()

	// The API returns "" for an unset optional string. Writing that straight
	// into state gives an attribute the practitioner never wrote a permanent
	// `null -> ""` diff.
	if got := optionalString("", types.StringNull()); !got.IsNull() {
		t.Errorf("optionalString(\"\", null) = %v, want null", got)
	}
	if got := optionalString("", types.StringValue("previous")); got.IsNull() || got.ValueString() != "" {
		t.Errorf("optionalString(\"\", \"previous\") = %v, want an empty string (the value really was cleared)", got)
	}
	if got := optionalString("value", types.StringNull()); got.ValueString() != "value" {
		t.Errorf("optionalString(\"value\", null) = %v, want \"value\"", got)
	}
}

func TestMetadataRoundTrip(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	var diagnostics diag.Diagnostics

	// An API response with no metadata must become a null map, not an empty
	// one — an empty map would diff against a config that omits the attribute.
	if got := metadataToState(ctx, nil, &diagnostics); !got.IsNull() {
		t.Errorf("metadataToState(nil) = %v, want a null map", got)
	}
	if got := metadataToState(ctx, map[string]string{}, &diagnostics); !got.IsNull() {
		t.Errorf("metadataToState(empty) = %v, want a null map", got)
	}

	populated := metadataToState(ctx, map[string]string{"team": "catalog"}, &diagnostics)
	if populated.IsNull() {
		t.Fatal("metadataToState({team: catalog}) returned null")
	}

	roundTripped := metadataToAPI(ctx, populated, &diagnostics)
	if roundTripped == nil || (*roundTripped)["team"] != "catalog" {
		t.Fatalf("metadataToAPI(metadataToState(x)) = %v, want the original map back", roundTripped)
	}
	if diagnostics.HasError() {
		t.Fatalf("round trip produced diagnostics: %+v", diagnostics)
	}

	if got := metadataToAPI(ctx, types.MapNull(types.StringType), &diagnostics); got != nil {
		t.Errorf("metadataToAPI(null) = %v, want nil so the field is omitted", got)
	}
}

// TestBrandImportRejectsABareID is the guard on the destroy-trap described on
// the resource: the brand read endpoint returns no organization, and
// organization_id is RequiresReplace, so an import that left it null would
// make the next plan propose destroying the brand that was just imported.
func TestBrandImportRejectsABareID(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	brand := &brandResource{}

	for name, importID := range map[string]string{
		"bare brand id":     "abcdefghijklmnopqrstuv",
		"empty":             "",
		"trailing slash":    "abcdefghijklmnopqrstuv/",
		"leading slash":     "/abcdefghijklmnopqrstuv",
		"organization only": "org1",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			response := importResponseFor(ctx, t, brand)
			brand.ImportState(ctx, resource.ImportStateRequest{ID: importID}, response)

			if !response.Diagnostics.HasError() {
				t.Fatalf("ImportState(%q) succeeded; want a rejection, because a bare ID leaves "+
					"organization_id null and the next plan would propose a destroy", importID)
			}
		})
	}
}

func TestBrandImportAcceptsTheCompositeID(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	brand := &brandResource{}

	response := importResponseFor(ctx, t, brand)
	brand.ImportState(ctx, resource.ImportStateRequest{ID: "org1/brand1"}, response)

	if response.Diagnostics.HasError() {
		t.Fatalf("ImportState(\"org1/brand1\") returned diagnostics: %+v", response.Diagnostics)
	}

	var got brandModel
	if diagnostics := response.State.Get(ctx, &got); diagnostics.HasError() {
		t.Fatalf("reading back the import state produced diagnostics: %+v", diagnostics)
	}
	if got.ID.ValueString() != "brand1" {
		t.Errorf("id = %q, want brand1", got.ID.ValueString())
	}
	if got.OrganizationID.ValueString() != "org1" {
		t.Errorf("organization_id = %q, want org1", got.OrganizationID.ValueString())
	}
}

func pointerTo(value string) *string { return &value }
