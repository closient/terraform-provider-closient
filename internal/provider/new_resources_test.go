package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	fwschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/closient/terraform-provider-closient/internal/client"
)

// requestLog records the requests a fake API received.
type requestLog struct {
	mutex    sync.Mutex
	requests []string
	bodies   []string
}

func (l *requestLog) add(r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	l.mutex.Lock()
	defer l.mutex.Unlock()
	l.requests = append(l.requests, r.Method+" "+r.URL.Path)
	l.bodies = append(l.bodies, string(body))
}

func (l *requestLog) saw(prefix string) bool {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	for _, request := range l.requests {
		if strings.HasPrefix(request, prefix) {
			return true
		}
	}
	return false
}

func (l *requestLog) bodyOf(prefix string) string {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	for index, request := range l.requests {
		if strings.HasPrefix(request, prefix) {
			return l.bodies[index]
		}
	}
	return ""
}

func fakeClient(t *testing.T, handler http.HandlerFunc) (*client.Client, *requestLog) {
	t.Helper()
	log := &requestLog{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(r)
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	apiClient, err := client.New(server.URL, "csb_test_key")
	if err != nil {
		t.Fatalf("client.New() returned an unexpected error: %v", err)
	}
	return apiClient, log
}

func schemaOf(t *testing.T, target resource.Resource) fwschema.Schema {
	t.Helper()
	response := &resource.SchemaResponse{}
	target.Schema(context.Background(), resource.SchemaRequest{}, response)
	if response.Diagnostics.HasError() {
		t.Fatalf("Schema() returned diagnostics: %+v", response.Diagnostics)
	}
	return response.Schema
}

func stateWith(ctx context.Context, t *testing.T, schema fwschema.Schema, model any) tfsdk.State {
	t.Helper()
	state := nullState(ctx, schema)
	if diagnostics := state.Set(ctx, model); diagnostics.HasError() {
		t.Fatalf("seeding state produced diagnostics: %+v", diagnostics)
	}
	return state
}

func planWith(ctx context.Context, t *testing.T, schema fwschema.Schema, model any) tfsdk.Plan {
	t.Helper()
	plan := tfsdk.Plan{Raw: tftypes.NewValue(schema.Type().TerraformType(ctx), nil), Schema: schema}
	if diagnostics := plan.Set(ctx, model); diagnostics.HasError() {
		t.Fatalf("seeding plan produced diagnostics: %+v", diagnostics)
	}
	return plan
}

// ---------------------------------------------------------------- product lot

const lotActiveJSON = `{"id":"lot1","name":"Std","description":"","target_field":"lot","format_string":"{YY}{####}",
"character_set":"GS1_AI82","check_digit_algorithm":"none","reset_condition":"never","reset_threshold":null,
"scope_kind":"per_product","starting_value":1,"max_collision_retries":5,"version":1,"parent_template_id":null,
"is_archived":false,"created":"2026-01-01T00:00:00Z","modified":"2026-01-01T00:00:00Z"}`

func lotArchivedJSON() string {
	return strings.Replace(lotActiveJSON, `"is_archived":false`, `"is_archived":true`, 1)
}

func seededLot(ctx context.Context, t *testing.T, instance *productLotResource) tfsdk.State {
	t.Helper()
	state := nullState(ctx, schemaOf(t, instance))
	if diagnostics := state.SetAttribute(ctx, path.Root("id"), "lot1"); diagnostics.HasError() {
		t.Fatalf("seeding state: %+v", diagnostics)
	}
	return state
}

func TestProductLotReadTreatsAnArchivedTemplateAsGone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	apiClient, _ := fakeClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, lotArchivedJSON())
	})
	instance := &productLotResource{client: apiClient}
	state := seededLot(ctx, t, instance)

	response := &resource.ReadResponse{State: state}
	instance.Read(ctx, resource.ReadRequest{State: state}, response)

	if response.Diagnostics.HasError() {
		t.Fatalf("Read() returned diagnostics: %+v", response.Diagnostics)
	}
	if !response.State.Raw.IsNull() {
		t.Fatal("Read() kept an archived lot template in state; archive is this resource's delete, " +
			"so an archived template must read as gone")
	}
}

func TestProductLotReadKeepsAnActiveTemplate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	apiClient, _ := fakeClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, lotActiveJSON)
	})
	instance := &productLotResource{client: apiClient}
	state := seededLot(ctx, t, instance)

	response := &resource.ReadResponse{State: state}
	instance.Read(ctx, resource.ReadRequest{State: state}, response)

	if response.Diagnostics.HasError() || response.State.Raw.IsNull() {
		t.Fatalf("Read() dropped or failed an active template: %+v", response.Diagnostics)
	}
	var got productLotModel
	response.State.Get(ctx, &got)
	if got.Name.ValueString() != "Std" || got.FormatString.ValueString() != "{YY}{####}" {
		t.Errorf("state = %+v, want the API's name and format", got)
	}
}

func TestProductLotDeleteArchivesRatherThanDeleting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	apiClient, log := fakeClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, lotArchivedJSON())
	})
	instance := &productLotResource{client: apiClient}
	state := seededLot(ctx, t, instance)

	response := &resource.DeleteResponse{State: state}
	instance.Delete(ctx, resource.DeleteRequest{State: state}, response)

	if response.Diagnostics.HasError() {
		t.Fatalf("Delete() returned diagnostics: %+v", response.Diagnostics)
	}
	if !log.saw("POST /products/api/v1/lots/templates/lot1/archive/") {
		t.Errorf("Delete() did not POST the archive endpoint; requests = %v", log.requests)
	}
	if log.saw("DELETE") {
		t.Errorf("Delete() issued an HTTP DELETE; the API has none for templates: %v", log.requests)
	}
}

func TestProductLotReadSurfacesAServerError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	apiClient, _ := fakeClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"detail":"boom"}`)
	})
	instance := &productLotResource{client: apiClient}
	state := seededLot(ctx, t, instance)

	response := &resource.ReadResponse{State: state}
	instance.Read(ctx, resource.ReadRequest{State: state}, response)
	if !response.Diagnostics.HasError() {
		t.Fatal("Read() swallowed a 500")
	}
}

func TestProductLotImportAcceptsABareID(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	instance := &productLotResource{}
	response := importResponseFor(ctx, t, instance)
	instance.ImportState(ctx, resource.ImportStateRequest{ID: "lot1"}, response)
	if response.Diagnostics.HasError() {
		t.Fatalf("ImportState() returned diagnostics: %+v", response.Diagnostics)
	}
	var got productLotModel
	response.State.Get(ctx, &got)
	if got.ID.ValueString() != "lot1" {
		t.Errorf("id = %q, want lot1", got.ID.ValueString())
	}
}

const ruleJSON = `{"id":"rule1","organization_id":"org1","scope_type":"PRODUCT","scope_id":"prod1","order_index":10,
"enabled":true,"absolute_start_at":null,"absolute_end_at":null,"annual_start_mmdd":null,"annual_end_mmdd":null,
"days_of_week":[0,1],"time_of_day_start":"09:00:00","time_of_day_end":null,"timezone":null,"link_type":null,
"location_countries":["US"],"location_regions":[],"location_cities":[],"destination_type":"CUSTOM_URL",
"custom_url":"https://example.com","on_custom_url_dead":"SKIP_RULE","section_anchor":null,"metadata":{},
"created":"2026-01-01T00:00:00Z","modified":"2026-01-01T00:00:00Z"}`

func newLink(t *testing.T, handler http.HandlerFunc) (*productLinkResource, *requestLog) {
	t.Helper()
	apiClient, log := fakeClient(t, handler)
	return &productLinkResource{client: apiClient}, log
}

func linkModel() productLinkModel {
	return productLinkModel{
		ID:              types.StringValue("rule1"),
		OrganizationID:  types.StringValue("org1"),
		ScopeType:       types.StringValue("PRODUCT"),
		ScopeID:         types.StringValue("prod1"),
		OrderIndex:      types.Int64Value(10),
		Enabled:         types.BoolValue(true),
		DaysOfWeek:      types.SetNull(types.Int64Type),
		LocationCountry: types.SetNull(types.StringType),
		LocationRegions: types.SetNull(types.StringType),
		LocationCities:  types.SetNull(types.StringType),
		DestinationType: types.StringValue("CUSTOM_URL"),
		CustomURL:       types.StringValue("https://example.com"),
		OnCustomURLDead: types.StringValue("SKIP_RULE"),
		Metadata:        types.MapNull(types.StringType),
		Created:         types.StringValue("2026-01-01T00:00:00Z"),
		Modified:        types.StringValue("2026-01-01T00:00:00Z"),
	}
}

// TestProductLinkUpdateSendsExplicitNullsToClearCriteria pins the PUT
// semantics: the rule endpoint clears a field only on an explicit null, so a
// criterion removed from configuration must still appear in the body as null.
func TestProductLinkUpdateSendsExplicitNullsToClearCriteria(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	instance, log := newLink(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, ruleJSON)
	})
	schema := schemaOf(t, instance)

	prior := linkModel()
	prior.TimeOfDayStart = types.StringValue("09:00")
	planned := linkModel() // time_of_day_start removed from configuration

	response := &resource.UpdateResponse{State: stateWith(ctx, t, schema, &prior)}
	instance.Update(ctx, resource.UpdateRequest{
		Plan:  planWith(ctx, t, schema, &planned),
		State: stateWith(ctx, t, schema, &prior),
	}, response)
	if response.Diagnostics.HasError() {
		t.Fatalf("Update() returned diagnostics: %+v", response.Diagnostics)
	}

	var body map[string]json.RawMessage
	if err := json.Unmarshal([]byte(log.bodyOf("PUT /resolver/api/v1/resolution-rules/rule1")), &body); err != nil {
		t.Fatalf("PUT body is not JSON: %v", err)
	}
	for _, key := range []string{"time_of_day_start", "days_of_week", "section_anchor", "metadata", "link_type", "location_countries"} {
		raw, present := body[key]
		if !present || string(raw) != "null" {
			t.Errorf("body[%q] = %s (present=%v), want an explicit null so the server clears it", key, raw, present)
		}
	}
}

func TestProductLinkReadNormalisesEquivalentValues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	instance, _ := newLink(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, ruleJSON)
	})
	schema := schemaOf(t, instance)

	prior := linkModel()
	prior.ScopeID = types.StringValue("00000000-0000-0000-0000-000000000001") // configured as a UUID
	prior.TimeOfDayStart = types.StringValue("09:00")                         // API echoes 09:00:00
	countries, _ := types.SetValueFrom(ctx, types.StringType, []string{"us"})
	prior.LocationCountry = countries
	state := stateWith(ctx, t, schema, &prior)

	response := &resource.ReadResponse{State: state}
	instance.Read(ctx, resource.ReadRequest{State: state}, response)
	if response.Diagnostics.HasError() {
		t.Fatalf("Read() returned diagnostics: %+v", response.Diagnostics)
	}
	var got productLinkModel
	response.State.Get(ctx, &got)
	if got.ScopeID.ValueString() != "00000000-0000-0000-0000-000000000001" {
		t.Errorf("scope_id = %q; overwriting a configured UUID would plan a replacement", got.ScopeID.ValueString())
	}
	if got.TimeOfDayStart.ValueString() != "09:00" {
		t.Errorf("time_of_day_start = %q, want 09:00 kept (equivalent to 09:00:00)", got.TimeOfDayStart.ValueString())
	}
	var kept []string
	got.LocationCountry.ElementsAs(ctx, &kept, false)
	if len(kept) != 1 || kept[0] != "us" {
		t.Errorf("location_countries = %v, want [us] kept (case-insensitive match)", kept)
	}
	if !got.LocationRegions.IsNull() {
		t.Errorf("location_regions = %v, want null for an empty list", got.LocationRegions)
	}
}

func TestProductLinkReadDropsA404AndSurfacesA500(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for status, wantGone := range map[int]bool{http.StatusNotFound: true, http.StatusInternalServerError: false} {
		instance, _ := newLink(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"detail":"x"}`)
		})
		model := linkModel()
		state := stateWith(ctx, t, schemaOf(t, instance), &model)
		response := &resource.ReadResponse{State: state}
		instance.Read(ctx, resource.ReadRequest{State: state}, response)
		if gone := response.State.Raw.IsNull(); gone != wantGone {
			t.Errorf("status %d: removed from state = %v, want %v", status, gone, wantGone)
		}
		if failed := response.Diagnostics.HasError(); failed == wantGone {
			t.Errorf("status %d: errored = %v, want %v", status, failed, !wantGone)
		}
	}
}

func TestProductLinkDuplicateOrderIndexSurfacesAsAnError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	instance, _ := newLink(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"detail":"order_index already used"}`)
	})
	schema := schemaOf(t, instance)
	planned := linkModel()
	planned.ID = types.StringUnknown()
	planned.Created = types.StringUnknown()
	planned.Modified = types.StringUnknown()

	response := &resource.CreateResponse{State: nullState(ctx, schema)}
	instance.Create(ctx, resource.CreateRequest{Plan: planWith(ctx, t, schema, &planned)}, response)
	if !response.Diagnostics.HasError() || !response.State.Raw.IsNull() {
		t.Fatal("Create() must fail and leave no state when the server rejects the order_index")
	}
}

func TestProductLinkImportAcceptsABareID(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	instance := &productLinkResource{}
	response := importResponseFor(ctx, t, instance)
	instance.ImportState(ctx, resource.ImportStateRequest{ID: "rule1"}, response)
	if response.Diagnostics.HasError() {
		t.Fatalf("ImportState() returned diagnostics: %+v", response.Diagnostics)
	}
}

func TestProductLinkDeleteCallsDelete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	instance, log := newLink(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	model := linkModel()
	state := stateWith(ctx, t, schemaOf(t, instance), &model)
	response := &resource.DeleteResponse{State: state}
	instance.Delete(ctx, resource.DeleteRequest{State: state}, response)
	if response.Diagnostics.HasError() || !log.saw("DELETE /resolver/api/v1/resolution-rules/rule1") {
		t.Fatalf("Delete() diagnostics %+v requests %v", response.Diagnostics, log.requests)
	}
}

// TestOrganizationDataSourceReadsByID drives the data source's Read against a
// fake API. Its model once shared the resource's `api_key` field, which its
// schema lacks, so every lookup failed with "Struct defines fields not
// found in object: api_key" (found by the acceptance suite).
func TestOrganizationDataSourceReadsByID(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	apiClient, log := fakeClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"id":"aBcDeFgHiJkLmNoPqRsTuV","name":"Fernhollow Pantry (Demo)","country":"US",`+
			`"is_brand":true,"metadata":{"managed_by":"terraform"}}`)
	})
	instance := &organizationDataSource{client: apiClient}

	schemaResponse := &datasource.SchemaResponse{}
	instance.Schema(ctx, datasource.SchemaRequest{}, schemaResponse)
	objectType := schemaResponse.Schema.Type().TerraformType(ctx)
	config := tfsdk.Config{
		Schema: schemaResponse.Schema,
		Raw: tftypes.NewValue(objectType, map[string]tftypes.Value{
			"id":       tftypes.NewValue(tftypes.String, "aBcDeFgHiJkLmNoPqRsTuV"),
			"name":     tftypes.NewValue(tftypes.String, nil),
			"country":  tftypes.NewValue(tftypes.String, nil),
			"is_brand": tftypes.NewValue(tftypes.Bool, nil),
			"metadata": tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, nil),
		}),
	}
	response := &datasource.ReadResponse{
		State: tfsdk.State{Schema: schemaResponse.Schema, Raw: tftypes.NewValue(objectType, nil)},
	}

	instance.Read(ctx, datasource.ReadRequest{Config: config}, response)
	if response.Diagnostics.HasError() {
		t.Fatalf("Read() diagnostics %+v", response.Diagnostics)
	}
	if !log.saw("GET /account/api/v1/organizations/aBcDeFgHiJkLmNoPqRsTuV") {
		t.Fatalf("Read() requests %v", log.requests)
	}
	var name types.String
	response.Diagnostics.Append(response.State.GetAttribute(ctx, path.Root("name"), &name)...)
	if name.ValueString() != "Fernhollow Pantry (Demo)" {
		t.Errorf("name = %q, want the organization's name", name.ValueString())
	}
}

// TestOrganizationReadNamesARefusedFoundingKey: once the founding key kept in
// state is revoked outside Terraform, every call answers 401. The diagnostic
// must name that key and the way out, not send the reader to the provider's
// own key, which is not the one being refused.
func TestOrganizationReadNamesARefusedFoundingKey(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	apiClient, log := fakeClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"detail":"Invalid API key"}`)
	})
	instance := &organizationResource{client: apiClient}
	state := stateWith(ctx, t, schemaOf(t, instance), &organizationModel{
		ID:       types.StringValue("aBcDeFgHiJkLmNoPqRsTuV"),
		Name:     types.StringValue("Fernhollow Pantry (Demo)"),
		Country:  types.StringValue("US"),
		IsBrand:  types.BoolValue(true),
		Metadata: types.MapNull(types.StringType),
		APIKey:   types.StringValue("csb_founding_key"),
	})

	response := &resource.ReadResponse{State: state}
	instance.Read(ctx, resource.ReadRequest{State: state}, response)
	if !response.Diagnostics.HasError() {
		t.Fatalf("Read() swallowed a 401; requests %v", log.requests)
	}
	summary := response.Diagnostics.Errors()[0].Summary()
	if !strings.Contains(summary, "founding key") {
		t.Errorf("diagnostic summary = %q, want it to name the refused founding key", summary)
	}
}

// TestProductLinkScopeIDIsKeptOnlyWhileTheScopeHolds: an unset scope_id keeps
// the server's value from state, unless the rule is replaced because its
// scope_type changed. Then the old rule's scope_id must not reach the create.
func TestProductLinkScopeIDIsKeptOnlyWhileTheScopeHolds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	schema := schemaOf(t, &productLinkResource{})
	prior := linkModel()

	for _, test := range []struct {
		scopeType string
		want      types.String
	}{
		{scopeType: "PRODUCT", want: types.StringValue("prod1")},
		{scopeType: "ORGANIZATION", want: types.StringUnknown()},
	} {
		planned := linkModel()
		planned.ScopeType = types.StringValue(test.scopeType)
		planned.ScopeID = types.StringUnknown()
		request := planmodifier.StringRequest{
			Path:        path.Root("scope_id"),
			ConfigValue: types.StringNull(),
			PlanValue:   types.StringUnknown(),
			StateValue:  prior.ScopeID,
			Plan:        planWith(ctx, t, schema, &planned),
			State:       stateWith(ctx, t, schema, &prior),
		}
		response := &planmodifier.StringResponse{PlanValue: request.PlanValue}
		// Run the modifiers the schema wires up, so the test covers that wiring.
		for _, modifier := range schema.Attributes["scope_id"].(fwschema.StringAttribute).PlanModifiers {
			modifier.PlanModifyString(ctx, request, response)
		}
		if response.Diagnostics.HasError() || !response.PlanValue.Equal(test.want) {
			t.Errorf("scope_type %s: planned scope_id = %s, want %s (diagnostics %v)",
				test.scopeType, response.PlanValue, test.want, response.Diagnostics)
		}
	}
}
