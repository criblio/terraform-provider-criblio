package provider

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// An update sends only what the configuration sets inside the Dataset block,
// plus schema defaults, even though the plan holds prior values for the rest.
func TestSearchDatasetUpdateRequestKeepsConfiguredValues(t *testing.T) {
	ctx := context.Background()
	var schemaResponse resource.SchemaResponse
	NewSearchDatasetResource().Schema(ctx, resource.SchemaRequest{}, &schemaResponse)
	objectType := schemaResponse.Schema.Type().TerraformType(ctx).(tftypes.Object)

	// The plan carries prior values for unconfigured attributes, both in the
	// block and inside the configured metadata object.
	planned := collectorPlanTestObject(objectType, map[string]any{
		"id": "stream_logs_v1", "description": "Logs", "provider_id": "lakehouse", "type": "cribl_search",
		"cribl_search_dataset": map[string]any{
			"id": "stream_logs_v1", "provider_id": "lakehouse", "engine": "tf_testing",
			"type":         "cribl_search",
			"time_created": int64(1796238978496),
			"view_name":    "stream_logs_v1_view",
			"metadata":     map[string]any{"enable_acceleration": false, "scan_mode": "quick"},
		},
	})
	configured := collectorPlanTestObject(objectType, map[string]any{
		"cribl_search_dataset": map[string]any{
			"id": "stream_logs_v1", "provider_id": "lakehouse", "engine": "tf_testing",
			"metadata": map[string]any{"enable_acceleration": false},
		},
	})
	planValue, err := schemaResponse.Schema.Type().ValueFromTerraform(ctx, planned)
	if err != nil {
		t.Fatal(err)
	}
	model, diags := searchDatasetUpdateRequest(ctx,
		tfsdk.Config{Raw: configured, Schema: schemaResponse.Schema}, planValue.(types.Object))
	if diags.HasError() {
		t.Fatalf("request: %v", diags)
	}

	// The request path is addressed by the top-level id.
	if got := searchDatasetID(model); got != "stream_logs_v1" {
		t.Errorf("request id = %q, want stream_logs_v1", got)
	}
	payload, err := json.Marshal(model)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(payload, &body); err != nil {
		t.Fatal(err)
	}
	// type comes from its schema default and was always sent; time_created and
	// view_name are API-owned values held only in state.
	want := []string{"engine", "id", "metadata", "provider", "type"}
	if got := slices.Sorted(maps.Keys(body)); !slices.Equal(got, want) {
		t.Errorf("body keys = %v, want %v", got, want)
	}
	if got := body["type"]; got != "cribl_search" {
		t.Errorf("body type = %v, want cribl_search", got)
	}
	// Inside the configured metadata object, the unconfigured scan_mode is
	// dropped as well.
	metadata, _ := body["metadata"].(map[string]any)
	if got := slices.Sorted(maps.Keys(metadata)); !slices.Equal(got, []string{"enableAcceleration"}) {
		t.Errorf("metadata keys = %v, want [enableAcceleration]", got)
	}
}
