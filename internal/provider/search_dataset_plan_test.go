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

// Reproduce the plan reported in GitHub issue #246: a Dataset whose
// configuration changes one attribute must not report every unconfigured
// computed attribute as "(known after apply)". Once the proposed new state
// differs from prior state at all, the framework rewrites each computed
// attribute with a null configuration value to unknown, so without plan
// modifiers a single edit renders roughly twenty unrelated attributes unknown.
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
	// The configuration names only the identity, the attribute being edited and
	// the acceleration toggle, as the reported configuration does.
	configBlock := func(filter string) map[string]any {
		return map[string]any{
			"id":       datasetID,
			"filter":   filter,
			"metadata": map[string]any{"enable_acceleration": false},
		}
	}
	// Everything else comes from the API. The attributes left out here are the
	// ones the API returns for no Lakehouse Dataset, so state legitimately
	// holds null for them.
	stateBlock := func(filter string) map[string]any {
		values := configBlock(filter)
		values["description"] = description
		values["provider_id"] = providerID
		values["type"] = datasetType
		values["event_storage_schema_version"] = int64(1)
		return values
	}
	// Terraform carries prior values into the proposed new state for computed
	// attributes whose configuration value is null, and configuration values
	// everywhere else.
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

	// The hoisted attributes repeat block values, which ModifyPlan projects.
	for name, want := range map[string]string{
		"id": datasetID, "description": description,
		"provider_id": providerID, "type": datasetType,
	} {
		if got := fields[name]; !got.Equal(tftypes.NewValue(tftypes.String, want)) {
			t.Errorf("planned %s = %s, want %q", name, got, want)
		}
	}
	// The block's own API-owned values survive, which is what the hoisted
	// attributes mirror.
	for name, want := range map[string]string{
		"description": description, "provider_id": providerID, "type": datasetType,
	} {
		if got := dataset[name]; !got.Equal(tftypes.NewValue(tftypes.String, want)) {
			t.Errorf("planned cribl_search_dataset.%s = %s, want %q", name, got, want)
		}
	}
	// The one configured change is planned, and an attribute state already
	// holds keeps its value instead of resolving at apply time.
	if got, want := dataset["filter"], tftypes.NewValue(tftypes.String, "b"); !got.Equal(want) {
		t.Errorf("planned filter = %s, want %s", got, want)
	}
	if got, want := dataset["event_storage_schema_version"], tftypes.NewValue(tftypes.Number, int64(1)); !got.Equal(want) {
		t.Errorf("planned event_storage_schema_version = %s, want %s", got, want)
	}
	// Attributes the API omits stay null rather than becoming unknown.
	for _, name := range []string{
		"auto_detect_region", "engine_deleted", "exclude_internal_fields", "favorite_count",
		"favorites", "is_favorited", "managed_by", "partitioning_scheme", "skip_event_time_filter",
		"stale_channel_flush_ms", "storage_classes", "tags", "time_created", "view_name",
		"expected_relative_time_range",
	} {
		if got := dataset[name]; !got.IsNull() {
			t.Errorf("planned %s = %s, want null", name, got)
		}
	}
	if got := metadata["earliest"]; !got.IsNull() {
		t.Errorf("planned metadata.earliest = %s, want null", got)
	}
	// Both of these can appear during the very apply that enables acceleration
	// or finishes a scan, so they are deliberately left to resolve then.
	if got := dataset["cache_connection_info"]; got.IsKnown() {
		t.Errorf("planned cache_connection_info = %s, want unknown", got)
	}
	if got := metadata["latest_run_info"]; got.IsKnown() {
		t.Errorf("planned metadata.latest_run_info = %s, want unknown", got)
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
