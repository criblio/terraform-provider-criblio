package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// searchUsageGroupRulesWithKnownAPIValues fills each rule's API-owned
// `description` and `metric` from the API response. They are computed inside
// `rules`, which reads keep from configuration, so nothing else resolves them
// after apply. Mirrors routesListWithKnownAPIValues: only unknown attributes are
// replaced, so configured values and the plan are unchanged.
func searchUsageGroupRulesWithKnownAPIValues(apiRules types.Object, stateRules types.Object) types.Object {
	if apiRules.IsNull() || apiRules.IsUnknown() || stateRules.IsNull() || stateRules.IsUnknown() {
		return stateRules
	}

	ctx := context.Background()
	stateAttributes := stateRules.Attributes()
	apiAttributes := apiRules.Attributes()
	changed := false

	for name, stateValue := range stateAttributes {
		stateRule, ok := stateValue.(types.Object)
		if !ok || stateRule.IsNull() || stateRule.IsUnknown() {
			continue
		}
		apiRule, ok := apiAttributes[name].(types.Object)
		if !ok || apiRule.IsNull() || apiRule.IsUnknown() {
			continue
		}
		merged, ok := ruleWithKnownAPIValues(ctx, apiRule, stateRule)
		if !ok {
			continue
		}
		stateAttributes[name] = merged
		changed = true
	}

	if !changed {
		return stateRules
	}
	merged, diags := types.ObjectValue(stateRules.AttributeTypes(ctx), stateAttributes)
	if diags.HasError() {
		return stateRules
	}
	return merged
}

// ruleWithKnownAPIValues copies API values into unknown attributes, reporting
// whether anything changed.
func ruleWithKnownAPIValues(ctx context.Context, apiRule, stateRule types.Object) (types.Object, bool) {
	attributes := stateRule.Attributes()
	apiRuleAttributes := apiRule.Attributes()
	changed := false

	for name, value := range attributes {
		if !value.IsUnknown() {
			continue
		}
		apiValue, ok := apiRuleAttributes[name]
		if !ok || apiValue.IsUnknown() {
			continue
		}
		attributes[name] = apiValue
		changed = true
	}
	if !changed {
		return stateRule, false
	}

	merged, diags := types.ObjectValue(stateRule.AttributeTypes(ctx), attributes)
	if diags.HasError() {
		return stateRule, false
	}
	return merged, true
}
