package provider

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/stretchr/testify/require"
)

func TestUpgradeCollectorStateJSON(t *testing.T) {
	upgraded, err := upgradeCollectorStateJSON([]byte(`{
		"id":"collector",
		"input_collector_rest":{"schedule":{"run":{"earliest":1700000000,"latest":-10.5}}},
		"input_collector_s3":null
	}`))
	if err != nil {
		t.Fatalf("upgradeCollectorStateJSON returned error: %v", err)
	}
	var state map[string]any
	if err := json.Unmarshal(upgraded, &state); err != nil {
		t.Fatalf("decode upgraded state: %v", err)
	}
	rest := state["input_collector_rest"].(map[string]any)
	run := rest["schedule"].(map[string]any)["run"].(map[string]any)
	if got := run["earliest"]; got != "1700000000" {
		t.Fatalf("earliest = %#v, want 1700000000", got)
	}
	if got := run["latest"]; got != "-10.5" {
		t.Fatalf("latest = %#v, want -10.5", got)
	}
}

// legacyRESTCollectorState is the shape provider 1.23.x wrote for a REST collector, reduced to the
// relevant keys. `scheduling` was removed from the schema in 1.23.210 but remains in prior state.
const legacyRESTCollectorState = `{
	"group_id": "default",
	"id": "repro",
	"input_collector_rest": {
		"id": "repro",
		"collector": {
			"type": "rest",
			"conf": {
				"collect_url": "'https://example.com/api'",
				"collect_method": "get",
				"authentication": "none",
				"discovery": { "discover_type": "none" },
				"scheduling": null
			}
		}
	}
}`

// Prior state can hold attributes that a later schema dropped. Every registered upgrader must skip
// them rather than fail the upgrade, otherwise the provider cannot be upgraded at all. See #271.
func TestCollectorStateUpgradeIgnoresRemovedAttributes(t *testing.T) {
	ctx := context.Background()
	collector := &CollectorResource{}
	var schemaResponse resource.SchemaResponse
	collector.Schema(ctx, resource.SchemaRequest{}, &schemaResponse)
	require.NotContains(t, collectorRESTConfAttributeNames(t, schemaResponse), "scheduling",
		"fixture no longer covers a removed attribute")

	for version, upgrader := range collector.UpgradeState(ctx) {
		var response resource.UpgradeStateResponse
		upgrader.StateUpgrader(ctx, resource.UpgradeStateRequest{
			RawState: &tfprotov6.RawState{JSON: []byte(legacyRESTCollectorState)},
		}, &response)
		require.False(t, response.Diagnostics.HasError(), "version %d: %v", version, response.Diagnostics)
		require.NotNil(t, response.DynamicValue)

		value, err := response.DynamicValue.Unmarshal(schemaResponse.Schema.Type().TerraformType(ctx))
		require.NoError(t, err)
		state := tfsdk.State{Schema: schemaResponse.Schema, Raw: value}

		// Attributes the schema still declares survive the upgrade unchanged.
		conf := path.Root("input_collector_rest").AtName("collector").AtName("conf")
		for attribute, want := range map[string]string{
			"collect_url":    "'https://example.com/api'",
			"collect_method": "get",
			"authentication": "none",
		} {
			var actual types.String
			require.False(t, state.GetAttribute(ctx, conf.AtName(attribute), &actual).HasError(),
				"version %d: read %s", version, attribute)
			require.Equal(t, want, actual.ValueString(), "version %d: %s", version, attribute)
		}
	}
}

// Providers before 1.23.x stored input.type as null. Prior state carrying that null is pinned into
// the plan by PreferConfigOrState, and the apply then returns the API's "collection", failing with
// "Provider produced inconsistent result after apply". The upgrade normalizes it.
func TestCollectorStateUpgradeNormalizesInputType(t *testing.T) {
	for name, prior := range map[string]string{
		"null type":    `{"input_collector_rest":{"input":{"type":null}}}`,
		"absent type":  `{"input_collector_rest":{"input":{}}}`,
		"null input":   `{"input_collector_rest":{"input":null}}`,
		"already set":  `{"input_collector_rest":{"input":{"type":"collection"}}}`,
		"other blocks": `{"input_collector_database":{"input":{"type":null}},"id":"events"}`,
	} {
		t.Run(name, func(t *testing.T) {
			for _, upgrade := range []func([]byte) ([]byte, error){upgradeCollectorStateJSON, upgradeCollectorSavedStateJSON} {
				upgraded, err := upgrade([]byte(prior))
				require.NoError(t, err)
				var state map[string]any
				require.NoError(t, json.Unmarshal(upgraded, &state))
				for key, value := range state {
					block, ok := value.(map[string]any)
					if !ok {
						continue
					}
					input, ok := block["input"].(map[string]any)
					if !ok {
						// A null input block is left alone; there is nothing to normalize.
						require.Nil(t, block["input"], "%s: %s", name, key)
						continue
					}
					require.Equal(t, "collection", input["type"], "%s: %s", name, key)
				}
			}
		})
	}
}

func collectorRESTConfAttributeNames(t *testing.T, response resource.SchemaResponse) []string {
	t.Helper()
	attribute, diagnostics := response.Schema.AttributeAtPath(context.Background(),
		path.Root("input_collector_rest").AtName("collector").AtName("conf"))
	require.False(t, diagnostics.HasError(), "%v", diagnostics)
	object, ok := attribute.GetType().(interface{ AttributeTypes() map[string]attr.Type })
	require.True(t, ok, "conf is %T, want an object type", attribute.GetType())
	names := make([]string, 0, len(object.AttributeTypes()))
	for name := range object.AttributeTypes() {
		names = append(names, name)
	}
	return names
}
