package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// Legacy Dataset Acceleration is rejected on Lakehouse Datasets before any API
// call (GitHub issue #246), and only there.
func TestSearchDatasetRejectsLakehouseAcceleration(t *testing.T) {
	ctx := context.Background()
	server := providerserver.NewProtocol6(New("test")())()
	var schemaResponse resource.SchemaResponse
	NewSearchDatasetResource().Schema(ctx, resource.SchemaRequest{}, &schemaResponse)
	objectType := schemaResponse.Schema.Type().TerraformType(ctx).(tftypes.Object)

	lakehouse := func(metadata any) map[string]any {
		return map[string]any{"cribl_search_dataset": map[string]any{
			"id": "stream_logs_v1", "provider_id": "lakehouse", "engine": "tf_testing", "metadata": metadata,
		}}
	}
	for _, tc := range []struct {
		name    string
		config  map[string]any
		wantErr bool
	}{
		{name: "lakehouse acceleration on", wantErr: true, config: lakehouse(map[string]any{
			"enable_acceleration": true, "scan_mode": "detailed", "earliest": "-30d",
		})},
		// Without earliest, the only error is still the one that explains why:
		// the earliest requirement does not apply to Lakehouse Datasets.
		{name: "lakehouse acceleration on without earliest", wantErr: true, config: lakehouse(map[string]any{
			"enable_acceleration": true,
		})},
		{name: "lakehouse acceleration off", config: lakehouse(map[string]any{"enable_acceleration": false})},
		{name: "lakehouse without metadata", config: lakehouse(nil)},
		{name: "lakehouse acceleration unknown", config: lakehouse(map[string]any{"enable_acceleration": tftypes.UnknownValue})},
		{name: "lakehouse metadata unknown", config: lakehouse(tftypes.UnknownValue)},
		// The API still accepts the flag on cloud storage Datasets.
		{name: "s3 acceleration on", config: map[string]any{"s3_dataset": map[string]any{
			"id": "logs", "bucket": "logs", "metadata": map[string]any{"enable_acceleration": true, "earliest": "-30d"},
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, err := server.ValidateResourceConfig(ctx, &tfprotov6.ValidateResourceConfigRequest{
				TypeName: "criblio_search_dataset",
				Config:   collectorPlanTestDynamic(t, collectorPlanTestObject(objectType, tc.config)),
			})
			if err != nil {
				t.Fatal(err)
			}
			var errs []*tfprotov6.Diagnostic
			for _, diagnostic := range response.Diagnostics {
				if diagnostic.Severity == tfprotov6.DiagnosticSeverityError {
					errs = append(errs, diagnostic)
				}
			}
			if !tc.wantErr {
				for _, diagnostic := range errs {
					t.Errorf("unexpected error: %s: %s", diagnostic.Summary, diagnostic.Detail)
				}
				return
			}
			if len(errs) != 1 {
				t.Fatalf("got %d errors, want 1: %v", len(errs), errs)
			}
			diagnostic := errs[0]
			if want := tftypes.NewAttributePath().WithAttributeName("cribl_search_dataset").
				WithAttributeName("metadata").WithAttributeName("enable_acceleration"); !diagnostic.Attribute.Equal(want) {
				t.Errorf("error attribute = %s, want %s", diagnostic.Attribute, want)
			}
			for _, want := range []string{"Only cloud storage based datasets are supported", "accelerated fields"} {
				if !strings.Contains(diagnostic.Detail, want) {
					t.Errorf("error detail %q does not mention %q", diagnostic.Detail, want)
				}
			}
		})
	}
}
