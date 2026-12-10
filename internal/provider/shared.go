package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/closient/terraform-provider-closient/internal/client"
)

// metadataToAPI converts a Terraform map attribute into the map the API
// expects. A null or unknown map becomes nil, which the client omits from the
// request body entirely — leaving server-side metadata untouched rather than
// clearing it.
func metadataToAPI(ctx context.Context, value types.Map, diagnostics *diag.Diagnostics) *map[string]string {
	if value.IsNull() || value.IsUnknown() {
		return nil
	}
	converted := make(map[string]string, len(value.Elements()))
	diagnostics.Append(value.ElementsAs(ctx, &converted, false)...)
	if diagnostics.HasError() {
		return nil
	}
	return &converted
}

// metadataToState converts API metadata back into a Terraform map.
//
// An absent or empty map from the API becomes a null map rather than an empty
// one. The API omits `metadata` when nothing was ever attached, and modelling
// that as `{}` would show a perpetual diff against a config that does not set
// the attribute at all.
func metadataToState(ctx context.Context, value map[string]string, diagnostics *diag.Diagnostics) types.Map {
	if len(value) == 0 {
		return types.MapNull(types.StringType)
	}
	converted, conversionDiagnostics := types.MapValueFrom(ctx, types.StringType, value)
	diagnostics.Append(conversionDiagnostics...)
	if diagnostics.HasError() {
		return types.MapNull(types.StringType)
	}
	return converted
}

// stringPointer returns a pointer to the attribute's value, or nil when the
// attribute is null or unknown.
//
// Every Closient update endpoint treats a null field as "leave unchanged", so
// nil here means "the practitioner did not ask for this field to change".
func stringPointer(value types.String) *string {
	if value.IsNull() || value.IsUnknown() {
		return nil
	}
	converted := value.ValueString()
	return &converted
}

// optionalString maps an API string that is documented to use "" for absent
// onto a Terraform value, preserving a null in state rather than flipping it
// to "".
//
// Without this, an Optional attribute the practitioner never set would come
// back from the API as "" and show as a permanent `null -> ""` diff.
func optionalString(apiValue string, priorValue types.String) types.String {
	if apiValue == "" && priorValue.IsNull() {
		return types.StringNull()
	}
	return types.StringValue(apiValue)
}

// errorSummary gives a resource-level diagnostic a title that distinguishes
// "your key is wrong" from "the request was rejected", because those need
// completely different fixes from the practitioner.
func errorSummary(operation string, err error) (string, string) {
	switch {
	case client.IsUnauthorized(err):
		return "Closient API rejected the credentials",
			"While attempting to " + operation + ", the API returned an authentication or authorization error. " +
				"Check that the API key is valid and that it belongs to an organization role permitted to perform " +
				"this operation (OWNER or MANAGER for most writes).\n\n" + err.Error()
	default:
		return "Closient API error",
			"Unable to " + operation + ".\n\n" + err.Error()
	}
}

// int64Pointer is the integer twin of stringPointer: nil for a null or unknown
// attribute, which the client omits from the request body.
func int64Pointer(value types.Int64) *int64 {
	if value.IsNull() || value.IsUnknown() {
		return nil
	}
	converted := value.ValueInt64()
	return &converted
}
