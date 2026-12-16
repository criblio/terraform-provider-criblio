package provider

import (
	"context"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func searchDatasetHoistedDescriptionPlanModifiers() []planmodifier.String {
	return []planmodifier.String{searchDatasetHoistedValue{field: "description"}}
}

func searchDatasetHoistedProviderIDPlanModifiers() []planmodifier.String {
	return []planmodifier.String{searchDatasetHoistedValue{field: "provider_id"}}
}

func searchDatasetHoistedTypePlanModifiers() []planmodifier.String {
	return []planmodifier.String{searchDatasetHoistedValue{field: "type"}}
}

// searchDatasetHoistedValue plans a top-level attribute from the same field of
// the active Dataset block: its planned value, or its prior value when the
// block leaves the field unconfigured. Unlike UseHoistedValue, the planned
// value wins, so an edit to the block is reflected.
type searchDatasetHoistedValue struct {
	field string
}

func (m searchDatasetHoistedValue) Description(context.Context) string {
	return "Plans the value from the active Dataset block."
}

func (m searchDatasetHoistedValue) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m searchDatasetHoistedValue) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !req.PlanValue.IsUnknown() {
		return
	}
	for _, block := range searchDatasetBlockNames() {
		var active types.Object
		if req.Plan.GetAttribute(ctx, path.Root(block), &active).HasError() || active.IsNull() || active.IsUnknown() {
			continue
		}
		field := path.Root(block).AtName(m.field)
		var planned types.String
		if !req.Plan.GetAttribute(ctx, field, &planned).HasError() && !planned.IsUnknown() && !planned.IsNull() {
			resp.PlanValue = planned
			return
		}
		var configured types.String
		if req.Config.GetAttribute(ctx, field, &configured).HasError() || !configured.IsNull() || req.State.Raw.IsNull() {
			return
		}
		var prior types.String
		if !req.State.GetAttribute(ctx, field, &prior).HasError() && !prior.IsUnknown() && !prior.IsNull() {
			resp.PlanValue = prior
		}
		return
	}
}

var searchDatasetBlockNames = sync.OnceValue(func() []string {
	var response resource.SchemaResponse
	(&SearchDatasetResource{}).Schema(context.Background(), resource.SchemaRequest{}, &response)
	var names []string
	for name, attribute := range response.Schema.Attributes {
		if _, ok := attribute.(schema.SingleNestedAttribute); ok {
			names = append(names, name)
		}
	}
	return names
})
