package stringplanmodifier

import (
	"context"

	"github.com/criblio/terraform-provider-criblio/internal/tfplanmodifiers/utils"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// UsePlannedHoistedValue returns a plan modifier that plans a hoisted parent
// attribute from the same field of the active oneOf variant: its planned value,
// or its prior value when the variant leaves the field unconfigured.
//
// Unlike UseHoistedValue, the planned value wins, so an edit to the variant
// block is reflected in the hoisted attribute. UseHoistedValue defers to state
// first (utils.FindActiveHoistedValue), which preserves API-returned values but
// pins a stale value whenever the user changes the block.
//
// sources is resolved per request, not fixed at construction, because callers
// derive the variant block names from the schema the request carries. A resource
// with over a hundred variants cannot keep a hand-written list, and this modifier
// is constructed while the schema is being built, so reading the schema eagerly
// would recurse. It also lets one hook serve resources that share a schema, such
// as criblio_destination and criblio_pack_destination.
func UsePlannedHoistedValue(sources func(planmodifier.StringRequest) []utils.HoistedSource) planmodifier.String {
	return usePlannedHoistedValue{sources: sources}
}

type usePlannedHoistedValue struct {
	sources func(planmodifier.StringRequest) []utils.HoistedSource
}

func (m usePlannedHoistedValue) Description(_ context.Context) string {
	return "Plans the value from the active oneOf variant block."
}

func (m usePlannedHoistedValue) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m usePlannedHoistedValue) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !req.PlanValue.IsUnknown() {
		return
	}
	for _, source := range m.sources(req) {
		var active types.Object
		if req.Plan.GetAttribute(ctx, source.AssociatedTypePath, &active).HasError() || active.IsNull() || active.IsUnknown() {
			continue
		}

		var planned types.String
		if !req.Plan.GetAttribute(ctx, source.FieldPath, &planned).HasError() && !planned.IsUnknown() && !planned.IsNull() {
			resp.PlanValue = planned
			return
		}

		// The block leaves the field unconfigured, so the prior value stands.
		// A configured-but-unknown value must keep resolving at apply time.
		var configured types.String
		if req.Config.GetAttribute(ctx, source.FieldPath, &configured).HasError() || !configured.IsNull() || req.State.Raw.IsNull() {
			return
		}
		var prior types.String
		if !req.State.GetAttribute(ctx, source.FieldPath, &prior).HasError() && !prior.IsUnknown() && !prior.IsNull() {
			resp.PlanValue = prior
			return
		}
		break
	}

	// No active block carries this field, so there is nothing to mirror. Keep the
	// attribute's own prior value instead of resolving it at apply: the hoisted
	// copy of an unset block field does not change on its own.
	if !req.StateValue.IsNull() && !req.StateValue.IsUnknown() {
		resp.PlanValue = req.StateValue
	}
}
