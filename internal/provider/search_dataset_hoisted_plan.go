package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// searchDatasetHoistedMirrors are the top-level attributes that repeat a value
// of the selected dataset block. `id` is excluded: ModifyPlan projects the
// configured block id itself, and a changed or unknown block id plans a
// replacement, where the prior id must not be promised for the Dataset that
// replaces it.
var searchDatasetHoistedMirrors = []string{"description", "provider_id", "type"}

// mirrorSearchDatasetHoistedAttributes copies the planned dataset block's
// description, provider_id and type into the hoisted top-level attributes.
//
// Those three are computed-only mirrors of block values that the API echoes
// back, so the framework renders them as "(known after apply)" on every plan
// that carries any change at all. Their prior value is not a safe substitute,
// because the block value the user edits is what the next apply returns. The
// block's own attributes keep their configured or prior value through
// UseStateForUnknown, so the planned block already holds the value the API will
// return; a null or unknown block value is left for the API to resolve.
func mirrorSearchDatasetHoistedAttributes(ctx context.Context, block path.Path, resp *resource.ModifyPlanResponse) {
	for _, name := range searchDatasetHoistedMirrors {
		var value types.String
		// Diagnostics are dropped rather than reported: a dataset variant that
		// does not carry the attribute simply has nothing to mirror.
		if diags := resp.Plan.GetAttribute(ctx, block.AtName(name), &value); diags.HasError() {
			continue
		}
		if value.IsNull() || value.IsUnknown() {
			continue
		}
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(name), value)...)
	}
}
