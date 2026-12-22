package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/criblio/terraform-provider-criblio/internal/restclient"
	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// Regression tests for https://github.com/criblio/terraform-provider-criblio/issues/270.

// searchDashboardStringConfig is what the API returns for a counter panel: plain strings bare.
var searchDashboardStringConfig = map[string]any{
	"type":    "counter.single",
	"label":   "",
	"payload": `{"a":1}`, // a string that already holds JSON is kept as is
	"count":   float64(3),
	"show":    true,
	"axis":    map[string]any{"min": float64(0)},
}

// searchDashboardStringConfigHCL is the same config as users write it: config = { type = jsonencode("counter.single") }.
var searchDashboardStringConfigHCL = map[string]string{
	"type":    `"counter.single"`,
	"label":   `""`,
	"payload": `{"a":1}`,
	"count":   `3`,
	"show":    `true`,
	"axis":    `{"min":0}`,
}

func TestSearchDashboardImportStoresStringConfigAsJSON(t *testing.T) {
	state := importSearchDashboardWithStringConfig(t, newSearchDashboardManagedResource())
	assertSearchDashboardConfigMatchesHCL(t, state)
}

func TestSearchDashboardStateUpgradeRepairsStringConfig(t *testing.T) {
	ctx := context.Background()
	// State as written by provider versions before the fix (the generated resource on its own).
	legacy := importSearchDashboardWithStringConfig(t, &SearchDashboardResource{})
	if bare := searchDashboardStateConfig(t, legacy)["type"].ValueString(); bare != "counter.single" {
		t.Fatalf("legacy state type = %q, want the bare string the old provider stored", bare)
	}
	if _, diags := jsontypes.NewNormalizedValue(`"counter.single"`).StringSemanticEquals(ctx, searchDashboardStateConfig(t, legacy)["type"]); !diags.HasError() {
		t.Fatal("legacy state must reproduce the semantic equality error")
	}

	res := newSearchDashboardManagedResource().(*searchDashboardManagedResource)
	upgraders := res.UpgradeState(ctx)
	upgrader, ok := upgraders[0]
	if !ok || upgrader.PriorSchema == nil || upgrader.PriorSchema.Version != 0 {
		t.Fatal("expected a version 0 state upgrader with a prior schema")
	}
	var schemaResp resource.SchemaResponse
	res.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	if schemaResp.Schema.Version != searchDashboardSchemaVersion {
		t.Fatalf("schema version = %d, want %d", schemaResp.Schema.Version, searchDashboardSchemaVersion)
	}
	req := resource.UpgradeStateRequest{State: &tfsdk.State{Schema: *upgrader.PriorSchema, Raw: legacy.Raw}}
	resp := resource.UpgradeStateResponse{State: tfsdk.State{Schema: schemaResp.Schema}}
	upgrader.StateUpgrader(ctx, req, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	assertSearchDashboardConfigMatchesHCL(t, resp.State)

	// Upgrading or reading already-valid state must not change it.
	again, err := repairSearchDashboardConfigValues(resp.State.Raw)
	if err != nil {
		t.Fatal(err)
	}
	if !again.Equal(resp.State.Raw) {
		t.Fatal("repairing valid state must be a no-op")
	}
}

func TestSearchDashboardConfigRepairOnlyTouchesConfigValues(t *testing.T) {
	value := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{
		"name":   tftypes.String,
		"config": tftypes.Map{ElementType: tftypes.String},
		"other":  tftypes.Map{ElementType: tftypes.String},
	}}, map[string]tftypes.Value{
		"name": tftypes.NewValue(tftypes.String, "counter.single"),
		"config": tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, map[string]tftypes.Value{
			"type": tftypes.NewValue(tftypes.String, "counter.single"),
			"null": tftypes.NewValue(tftypes.String, nil),
		}),
		"other": tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, map[string]tftypes.Value{
			"type": tftypes.NewValue(tftypes.String, "counter.single"),
		}),
	})
	repaired, err := repairSearchDashboardConfigValues(value)
	if err != nil {
		t.Fatal(err)
	}
	var attrs map[string]tftypes.Value
	if err := repaired.As(&attrs); err != nil {
		t.Fatal(err)
	}
	expectString := func(v tftypes.Value, want string) {
		t.Helper()
		var got string
		if err := v.As(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	expectString(attrs["name"], "counter.single")
	var config, other map[string]tftypes.Value
	if err := attrs["config"].As(&config); err != nil {
		t.Fatal(err)
	}
	if err := attrs["other"].As(&other); err != nil {
		t.Fatal(err)
	}
	expectString(config["type"], `"counter.single"`)
	if !config["null"].IsNull() {
		t.Fatal("null config values must stay null")
	}
	expectString(other["type"], "counter.single")
}

// importSearchDashboardWithStringConfig runs import + Read against a fake API that returns a
// dashboard whose first element config holds plain strings, and returns the resulting state.
func importSearchDashboardWithStringConfig(t *testing.T, res resource.Resource) tfsdk.State {
	t.Helper()
	dashboard := searchDashboardJSON(t, searchDashboardMetricFixture(t))
	dashboard["elements"].([]any)[0].(map[string]any)["config"] = searchDashboardStringConfig
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet {
			t.Errorf("unexpected API method: %s", request.Method)
		}
		writer.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(writer).Encode(map[string]any{"items": []any{dashboard}}); err != nil {
			t.Errorf("encode API response: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	api := newSearchDashboardAPI(restclient.New(restclient.Config{BaseURL: server.URL, BearerToken: "test-token"}))
	switch typed := res.(type) {
	case *searchDashboardManagedResource:
		typed.api = api
	case *SearchDashboardResource:
		typed.api = api
	default:
		t.Fatalf("unexpected resource type %T", res)
	}

	ctx := context.Background()
	var schemaResp resource.SchemaResponse
	res.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	imported := resource.ImportStateResponse{State: tfsdk.State{
		Schema: schemaResp.Schema,
		Raw:    tftypes.NewValue(schemaResp.Schema.Type().TerraformType(ctx), nil),
	}}
	res.(resource.ResourceWithImportState).ImportState(ctx, resource.ImportStateRequest{ID: "pai7wm0s3"}, &imported)
	if imported.Diagnostics.HasError() {
		t.Fatal(imported.Diagnostics)
	}
	read := resource.ReadResponse{State: imported.State}
	res.Read(ctx, resource.ReadRequest{State: imported.State}, &read)
	if read.Diagnostics.HasError() {
		t.Fatal(read.Diagnostics)
	}
	return read.State
}

// searchDashboardStateConfig returns the config map of the first element, whichever element kind holds it.
func searchDashboardStateConfig(t *testing.T, state tfsdk.State) map[string]jsontypes.Normalized {
	t.Helper()
	var model SearchDashboardModel
	if diags := state.Get(context.Background(), &model); diags.HasError() {
		t.Fatal(diags)
	}
	element := model.Elements.Elements()[0].(types.Object)
	for _, branch := range element.Attributes() {
		object, ok := branch.(types.Object)
		if !ok || object.IsNull() || object.IsUnknown() {
			continue
		}
		config, ok := object.Attributes()["config"].(types.Map)
		if !ok || len(config.Elements()) == 0 {
			continue
		}
		output := make(map[string]jsontypes.Normalized, len(config.Elements()))
		for key, value := range config.Elements() {
			output[key] = value.(jsontypes.Normalized)
		}
		return output
	}
	t.Fatal("no element config found in state")
	return nil
}

func assertSearchDashboardConfigMatchesHCL(t *testing.T, state tfsdk.State) {
	t.Helper()
	config := searchDashboardStateConfig(t, state)
	if len(config) != len(searchDashboardStringConfigHCL) {
		t.Fatalf("config has %d keys, want %d", len(config), len(searchDashboardStringConfigHCL))
	}
	for key, hcl := range searchDashboardStringConfigHCL {
		stored := config[key]
		if !json.Valid([]byte(stored.ValueString())) {
			t.Errorf("%s: state value %q is not valid JSON", key, stored.ValueString())
		}
		equal, diags := jsontypes.NewNormalizedValue(hcl).StringSemanticEquals(context.Background(), stored)
		if diags.HasError() {
			t.Fatalf("%s: semantic equality error: %v", key, diags)
		}
		if !equal {
			t.Errorf("%s: state %s not semantically equal to config %s", key, stored.ValueString(), hcl)
		}
	}
}
