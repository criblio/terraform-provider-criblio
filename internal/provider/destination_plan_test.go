package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

const destinationPlanBlock = "output_splunk"

func destinationPlanObjectType(ctx context.Context, t *testing.T) tftypes.Object {
	t.Helper()
	var schemaResponse resource.SchemaResponse
	NewDestinationResource().Schema(ctx, resource.SchemaRequest{}, &schemaResponse)
	return schemaResponse.Schema.Type().TerraformType(ctx).(tftypes.Object)
}

func destinationPlan(ctx context.Context, t *testing.T, objectType tftypes.Object, prior, config, proposed map[string]any) map[string]tftypes.Value {
	t.Helper()
	server := providerserver.NewProtocol6(New("test")())()
	response, err := server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName:         "criblio_destination",
		PriorState:       collectorPlanTestDynamic(t, collectorPlanTestObject(objectType, prior)),
		Config:           collectorPlanTestDynamic(t, collectorPlanTestObject(objectType, config)),
		ProposedNewState: collectorPlanTestDynamic(t, collectorPlanTestObject(objectType, proposed)),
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
	return fields
}

// Root environment, pipeline and type mirror the active output block, so an edit
// to the block is reflected rather than reported as "(known after apply)" (#246),
// and an unconfigured field keeps the value refresh stored.
func TestDestinationHoistedAttributesFollowBlock(t *testing.T) {
	ctx := context.Background()
	objectType := destinationPlanObjectType(ctx, t)

	for _, tc := range []struct {
		name         string
		configured   string
		proposed     any
		wantPipeline string
	}{
		{name: "edited", configured: "new-pipeline", proposed: "new-pipeline", wantPipeline: "new-pipeline"},
		{name: "unconfigured keeps prior", proposed: "main", wantPipeline: "main"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configBlock := map[string]any{"id": "probe", "host": "splunk.internal"}
			if tc.configured != "" {
				configBlock["pipeline"] = tc.configured
			}
			fields := destinationPlan(ctx, t, objectType,
				map[string]any{
					"group_id": "default", "id": "probe", "environment": "", "pipeline": "main", "type": "splunk",
					destinationPlanBlock: map[string]any{"id": "probe", "host": "splunk.internal", "pipeline": "main", "type": "splunk"},
				},
				map[string]any{"group_id": "default", "id": "probe", destinationPlanBlock: configBlock},
				map[string]any{
					"group_id": "default", "id": "probe", "environment": "", "pipeline": "main", "type": "splunk",
					destinationPlanBlock: map[string]any{"id": "probe", "host": "splunk.internal", "pipeline": tc.proposed, "type": "splunk"},
				},
			)

			if got, want := fields["pipeline"], tftypes.NewValue(tftypes.String, tc.wantPipeline); !got.Equal(want) {
				t.Errorf("planned root pipeline = %s, want %s", got, want)
			}
			if got, want := fields["type"], tftypes.NewValue(tftypes.String, "splunk"); !got.Equal(want) {
				t.Errorf("planned root type = %s, want %s", got, want)
			}
			// No output block carries environment here, so the attribute's own
			// prior value stands rather than resolving at apply.
			if got := fields["environment"]; !got.IsKnown() {
				t.Errorf("planned root environment = %s, want a known value", got)
			}
		})
	}
}

// One hook serves criblio_destination and criblio_pack_destination, which hoist
// these attributes from the same OutputResponse schema. The block names come
// from the schema the request carries, so the Pack resource resolves its own.
func TestPackDestinationHoistedAttributesFollowBlock(t *testing.T) {
	ctx := context.Background()
	var schemaResponse resource.SchemaResponse
	NewPackDestinationResource().Schema(ctx, resource.SchemaRequest{}, &schemaResponse)
	objectType := schemaResponse.Schema.Type().TerraformType(ctx).(tftypes.Object)

	server := providerserver.NewProtocol6(New("test")())()
	root := map[string]any{
		"group_id": "default", "pack": "demo", "id": "probe", "environment": "", "pipeline": "main", "type": "splunk",
		destinationPlanBlock: map[string]any{"id": "probe", "host": "splunk.internal", "pipeline": "main", "type": "splunk"},
	}
	proposed := map[string]any{
		"group_id": "default", "pack": "demo", "id": "probe", "environment": "", "pipeline": "main", "type": "splunk",
		destinationPlanBlock: map[string]any{"id": "probe", "host": "splunk.internal", "pipeline": "edited", "type": "splunk"},
	}
	config := map[string]any{
		"group_id": "default", "pack": "demo", "id": "probe",
		destinationPlanBlock: map[string]any{"id": "probe", "host": "splunk.internal", "pipeline": "edited"},
	}

	response, err := server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName:         "criblio_pack_destination",
		PriorState:       collectorPlanTestDynamic(t, collectorPlanTestObject(objectType, root)),
		Config:           collectorPlanTestDynamic(t, collectorPlanTestObject(objectType, config)),
		ProposedNewState: collectorPlanTestDynamic(t, collectorPlanTestObject(objectType, proposed)),
	})
	if err != nil {
		t.Fatal(err)
	}
	planned, err := response.PlannedState.Unmarshal(objectType)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]tftypes.Value
	if err := planned.As(&fields); err != nil {
		t.Fatal(err)
	}
	if got, want := fields["pipeline"], tftypes.NewValue(tftypes.String, "edited"); !got.Equal(want) {
		t.Errorf("planned root pipeline = %s, want %s", got, want)
	}
}
