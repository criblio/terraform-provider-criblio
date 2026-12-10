package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.ResourceWithValidateConfig = &SearchDatasetResource{}

var searchDatasetLakehouseAccelerationPath = path.Root("cribl_search_dataset").AtName("metadata").AtName("enable_acceleration")

// ValidateConfig rejects enable_acceleration = true on Lakehouse Datasets,
// which the API refuses with HTTP 500 (#246). false stays allowed.
func (r *SearchDatasetResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var enabled types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, searchDatasetLakehouseAccelerationPath, &enabled)...)
	if resp.Diagnostics.HasError() || enabled.IsNull() || enabled.IsUnknown() || !enabled.ValueBool() {
		return
	}
	resp.Diagnostics.AddAttributeError(
		searchDatasetLakehouseAccelerationPath,
		"Dataset acceleration is not supported for Lakehouse Datasets",
		"Cribl Search rejects enable_acceleration = true on cribl_search_dataset (Lakehouse) Datasets: "+
			"\"Acceleration is not supported for dataset type cribl_search. Only cloud storage based datasets are supported.\" "+
			"The apply fails, and Terraform plans the change again on every run.\n\n"+
			"Remove enable_acceleration, scan_mode, field_list and earliest from metadata, or set enable_acceleration = false. "+
			"To speed up searches on a Lakehouse Dataset, configure accelerated fields for it in Cribl Search.",
	)
}
