package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// Exercise framework unknown marking and resource plan modification for every
// dataset variant, discovering variants from the actual resource schema.
func TestSearchDatasetIDPlan(t *testing.T) {
	ctx := context.Background()
	server := providerserver.NewProtocol6(New("test")())()
	var schema resource.SchemaResponse
	NewSearchDatasetResource().Schema(ctx, resource.SchemaRequest{}, &schema)
	objectType := schema.Schema.Type().TerraformType(ctx).(tftypes.Object)
	variants := 0
	for block, typ := range objectType.AttributeTypes {
		if _, ok := typ.(tftypes.Object); !ok {
			continue
		}
		variants++
		for _, tc := range []struct {
			name         string
			id           any
			priorID      string
			want         any
			replace      bool
			unknownBlock bool
		}{
			{name: "known", id: "logs", want: "logs"},
			{name: "unknown", id: tftypes.UnknownValue, want: tftypes.UnknownValue},
			{name: "omitted", want: tftypes.UnknownValue},
			{name: "unknown block", unknownBlock: true, want: tftypes.UnknownValue},
			{name: "imported", id: "logs", priorID: "logs", want: "logs"},
			{name: "changed", id: "new-logs", priorID: "logs", want: "new-logs", replace: true},
			{name: "unknown update", id: tftypes.UnknownValue, priorID: "logs", want: tftypes.UnknownValue, replace: true},
			{name: "unknown block update", unknownBlock: true, priorID: "logs", want: tftypes.UnknownValue, replace: true},
			{name: "omitted update", priorID: "logs", want: tftypes.UnknownValue},
		} {
			t.Run(block+"/"+tc.name, func(t *testing.T) {
				var nested any = map[string]any{"id": tc.id}
				if tc.unknownBlock {
					nested = tftypes.UnknownValue
				}
				config := collectorPlanTestObject(objectType, map[string]any{block: nested})
				plan := collectorPlanTestObject(objectType, map[string]any{block: nested, "id": tftypes.UnknownValue})
				state := tftypes.NewValue(objectType, nil)
				if tc.priorID != "" {
					state = collectorPlanTestObject(objectType, map[string]any{block: map[string]any{"id": tc.priorID}, "id": tc.priorID})
				}
				response, err := server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
					TypeName: "criblio_search_dataset", PriorState: collectorPlanTestDynamic(t, state),
					Config: collectorPlanTestDynamic(t, config), ProposedNewState: collectorPlanTestDynamic(t, plan),
				})
				if err != nil {
					t.Fatal(err)
				}
				for _, diagnostic := range response.Diagnostics {
					if diagnostic.Severity == tfprotov6.DiagnosticSeverityError {
						t.Fatalf("plan: %s: %s", diagnostic.Summary, diagnostic.Detail)
					}
				}
				planned, err := response.PlannedState.Unmarshal(objectType)
				if err != nil {
					t.Fatal(err)
				}
				var fields map[string]tftypes.Value
				if err := planned.As(&fields); err != nil {
					t.Fatal(err)
				}
				if want := tftypes.NewValue(tftypes.String, tc.want); !fields["id"].Equal(want) {
					t.Errorf("planned ID = %s, want %s", fields["id"], want)
				}
				if got := len(response.RequiresReplace) > 0; got != tc.replace {
					t.Errorf("requires replacement = %t, want %t", got, tc.replace)
				}
			})
		}
	}
	if variants == 0 {
		t.Fatal("no dataset variants tested")
	}
}

// A one-attribute change keeps stable Lakehouse settings at their prior values
// and leaves server-owned values unknown (#246).
func TestSearchDatasetComputedPlanNoise(t *testing.T) {
	ctx := context.Background()
	server := providerserver.NewProtocol6(New("test")())()
	var schemaResponse resource.SchemaResponse
	NewSearchDatasetResource().Schema(ctx, resource.SchemaRequest{}, &schemaResponse)
	objectType := schemaResponse.Schema.Type().TerraformType(ctx).(tftypes.Object)

	const (
		datasetID   = "stream_logs_v1"
		description = "Stream logs from orgs"
		providerID  = "lakehouse"
		datasetType = "cribl_search"
	)
	configBlock := func(filter string) map[string]any {
		return map[string]any{
			"id":       datasetID,
			"filter":   filter,
			"metadata": map[string]any{"enable_acceleration": false},
		}
	}
	stateBlock := func(filter string) map[string]any {
		values := configBlock(filter)
		values["description"] = description
		values["provider_id"] = providerID
		values["type"] = datasetType
		values["event_storage_schema_version"] = int64(1)
		return values
	}
	priorState := map[string]any{
		"cribl_search_dataset": stateBlock("a"),
		"id":                   datasetID,
		"description":          description,
		"provider_id":          providerID,
		"type":                 datasetType,
	}
	proposedState := map[string]any{
		"cribl_search_dataset": stateBlock("b"),
		"id":                   datasetID,
		"description":          description,
		"provider_id":          providerID,
		"type":                 datasetType,
	}
	response, err := server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName:   "criblio_search_dataset",
		PriorState: collectorPlanTestDynamic(t, collectorPlanTestObject(objectType, priorState)),
		Config: collectorPlanTestDynamic(t, collectorPlanTestObject(objectType, map[string]any{
			"cribl_search_dataset": configBlock("b"),
		})),
		ProposedNewState: collectorPlanTestDynamic(t, collectorPlanTestObject(objectType, proposedState)),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, diagnostic := range response.Diagnostics {
		if diagnostic.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("plan: %s: %s", diagnostic.Summary, diagnostic.Detail)
		}
	}
	planned, err := response.PlannedState.Unmarshal(objectType)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]tftypes.Value
	if err := planned.As(&fields); err != nil {
		t.Fatal(err)
	}
	var dataset map[string]tftypes.Value
	if err := fields["cribl_search_dataset"].As(&dataset); err != nil {
		t.Fatal(err)
	}
	var metadata map[string]tftypes.Value
	if err := dataset["metadata"].As(&metadata); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{
		"id": datasetID, "description": description,
		"provider_id": providerID, "type": datasetType,
	} {
		if got := fields[name]; !got.Equal(tftypes.NewValue(tftypes.String, want)) {
			t.Errorf("planned %s = %s, want %q", name, got, want)
		}
	}
	for name, want := range map[string]string{
		"description": description, "provider_id": providerID, "type": datasetType,
	} {
		if got := dataset[name]; !got.Equal(tftypes.NewValue(tftypes.String, want)) {
			t.Errorf("planned cribl_search_dataset.%s = %s, want %q", name, got, want)
		}
	}
	if got, want := dataset["filter"], tftypes.NewValue(tftypes.String, "b"); !got.Equal(want) {
		t.Errorf("planned filter = %s, want %s", got, want)
	}
	if got, want := dataset["event_storage_schema_version"], tftypes.NewValue(tftypes.Number, int64(1)); !got.Equal(want) {
		t.Errorf("planned event_storage_schema_version = %s, want %s", got, want)
	}
	// Stable settings the API omits stay null.
	for _, name := range []string{
		"auto_detect_region", "exclude_internal_fields", "expected_relative_time_range", "partitioning_scheme",
		"skip_event_time_filter", "stale_channel_flush_ms", "storage_classes", "tags",
	} {
		if got := dataset[name]; !got.IsNull() {
			t.Errorf("planned %s = %s, want null", name, got)
		}
	}
	// Server-owned values can change during apply, so they stay unknown.
	for _, name := range []string{
		"cache_connection_info", "engine_deleted", "favorite_count", "favorites", "is_favorited",
		"managed_by", "time_created", "view_name",
	} {
		if got := dataset[name]; got.IsKnown() {
			t.Errorf("planned %s = %s, want unknown", name, got)
		}
	}
	for _, name := range []string{"earliest", "field_list", "latest_run_info", "scan_mode"} {
		if got := metadata[name]; got.IsKnown() {
			t.Errorf("planned metadata.%s = %s, want unknown", name, got)
		}
	}
}

func TestSearchDatasetIDDestroyPlan(t *testing.T) {
	ctx := context.Background()
	server := providerserver.NewProtocol6(New("test")())()
	var schema resource.SchemaResponse
	NewSearchDatasetResource().Schema(ctx, resource.SchemaRequest{}, &schema)
	typ := schema.Schema.Type().TerraformType(ctx).(tftypes.Object)
	null := collectorPlanTestDynamic(t, tftypes.NewValue(typ, nil))
	state := collectorPlanTestDynamic(t, collectorPlanTestObject(typ, map[string]any{
		"id": "logs", "s3_dataset": map[string]any{"id": "logs"},
	}))
	resp, err := server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName: "criblio_search_dataset", Config: null, ProposedNewState: null, PriorState: state,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, diagnostic := range resp.Diagnostics {
		if diagnostic.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("destroy plan: %s: %s", diagnostic.Summary, diagnostic.Detail)
		}
	}
	plan, err := resp.PlannedState.Unmarshal(typ)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.IsNull() || len(resp.RequiresReplace) != 0 {
		t.Fatal("destroy plan was modified")
	}
}
