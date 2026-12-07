package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.ResourceWithValidateConfig = &SearchDatasetResource{}

// searchDatasetLakehouseAccelerationPath is the legacy Dataset Acceleration
// switch on a Lakehouse (cribl_search) Dataset.
var searchDatasetLakehouseAccelerationPath = path.Root("cribl_search_dataset").AtName("metadata").AtName("enable_acceleration")

// ValidateConfig rejects legacy Dataset Acceleration on Lakehouse Datasets.
//
// Cribl Search refuses `enableAcceleration: true` for the cribl_search type on
// both create and update, with HTTP 500 "Acceleration is not supported for
// dataset type cribl_search. Only cloud storage based datasets are supported."
// Because the change can never be applied, Terraform plans it again on every
// run and the apply fails each time (GitHub issue #246). Reporting it during
// validate and plan gives users the reason and the fix before any API call.
//
// Only true is rejected: the API itself reports false for Lakehouse Datasets,
// so configurations that state false must keep working. Other Dataset types are
// left alone, because the API still accepts the flag for cloud storage Datasets.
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
