package provider

import (
	"sort"

	custom_stringplanmodifier "github.com/criblio/terraform-provider-criblio/internal/tfplanmodifiers/stringplanmodifier"
	"github.com/criblio/terraform-provider-criblio/internal/tfplanmodifiers/utils"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
)

// Root environment, pipeline and type mirror the active output block, which the
// user can change, so their prior value is not what the next apply returns.
// UseStateForUnknown would pin a stale value whenever the block is edited;
// UsePlannedHoistedValue projects the planned block value into them instead.
//
// criblio_destination and criblio_pack_destination hoist these from the same
// OutputResponse schema, so one overlay annotation names one hook for both. The
// output block names are read from the schema the request carries rather than
// bound to a resource, which keeps a single hook correct for either.

func destinationHoistedEnvironmentPlanModifiers() []planmodifier.String {
	return destinationHoistedPlanModifiers("environment")
}

func destinationHoistedPipelinePlanModifiers() []planmodifier.String {
	return destinationHoistedPlanModifiers("pipeline")
}

func destinationHoistedTypePlanModifiers() []planmodifier.String {
	return destinationHoistedPlanModifiers("type")
}

func destinationHoistedPlanModifiers(fieldName string) []planmodifier.String {
	return []planmodifier.String{
		custom_stringplanmodifier.UsePlannedHoistedValue(func(req planmodifier.StringRequest) []utils.HoistedSource {
			var sources []utils.HoistedSource
			for _, blockName := range outputBlockNames(req) {
				root := path.Root(blockName)
				sources = append(sources, utils.HoistedSource{
					AssociatedTypePath: root,
					FieldPath:          root.AtName(fieldName),
				})
			}
			return sources
		}),
	}
}

// outputBlockNames lists the request's output blocks in a stable order. The
// destination resources carry over a hundred, so a hand-maintained list like
// collectorBlockNames is not practical.
func outputBlockNames(req planmodifier.StringRequest) []string {
	var names []string
	for name, attribute := range req.Plan.Schema.GetAttributes() {
		if _, ok := attribute.(schema.SingleNestedAttribute); ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}
