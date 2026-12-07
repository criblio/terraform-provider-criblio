package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// searchDatasetUpdateRequest builds the model to PATCH from the plan, keeping
// inside each Dataset block only the attributes the configuration sets.
//
// Computed attributes in a Dataset block carry UseStateForUnknown, so the plan
// holds their prior values instead of unknowns. That keeps plans quiet (GitHub
// issue #246), but the request is built from planned values, so without this
// filter an update would write back every value Terraform holds in state,
// including ones the API owns, such as favorites, isFavorited and timeCreated.
// Before those plan modifiers existed, unconfigured computed attributes were
// unknown and therefore left out of the request. This restores that request
// shape: an attribute the configuration leaves null is omitted unless its schema
// has a default, which was always sent. Nested objects such as metadata are
// filtered the same way.
//
// Only the request changes. State is still written from the plan and the API
// response, and the top-level attributes are kept as planned, because the
// request path is addressed by the top-level id.
func searchDatasetUpdateRequest(ctx context.Context, config tfsdk.Config, plan types.Object) (SearchDatasetModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	var model SearchDatasetModel

	var configured types.Object
	diags.Append(config.Get(ctx, &configured)...)
	if diags.HasError() {
		return model, diags
	}
	var schemaResponse resource.SchemaResponse
	(&SearchDatasetResource{}).Schema(ctx, resource.SchemaRequest{}, &schemaResponse)

	request := plan
	if !plan.IsNull() && !plan.IsUnknown() && !configured.IsNull() && !configured.IsUnknown() {
		values := plan.Attributes()
		configuredValues := configured.Attributes()
		for name, value := range values {
			block, ok := schemaResponse.Schema.Attributes[name].(schema.SingleNestedAttribute)
			if !ok {
				continue
			}
			planned, plannedOK := value.(types.Object)
			configuredBlock, configuredOK := configuredValues[name].(types.Object)
			if !plannedOK || !configuredOK {
				continue
			}
			filtered, filterDiags := searchDatasetConfiguredOnly(ctx, planned, configuredBlock, block.Attributes)
			diags.Append(filterDiags...)
			values[name] = filtered
		}
		object, objectDiags := types.ObjectValue(plan.AttributeTypes(ctx), values)
		diags.Append(objectDiags...)
		if diags.HasError() {
			return model, diags
		}
		request = object
	}
	diags.Append(request.As(ctx, &model, basetypes.ObjectAsOptions{
		UnhandledNullAsEmpty:    true,
		UnhandledUnknownAsEmpty: true,
	})...)
	return model, diags
}

// searchDatasetConfiguredOnly returns planned with every attribute that the
// configuration leaves null, and whose schema has no default, set to null.
// Single nested objects that are configured are filtered recursively; lists and
// maps are kept as planned, because their elements come from configuration.
func searchDatasetConfiguredOnly(ctx context.Context, planned, configured types.Object, attributes map[string]schema.Attribute) (types.Object, diag.Diagnostics) {
	var diags diag.Diagnostics
	if planned.IsNull() || planned.IsUnknown() || configured.IsNull() || configured.IsUnknown() {
		return planned, diags
	}
	values := planned.Attributes()
	configuredValues := configured.Attributes()
	for name, value := range values {
		configuredValue, ok := configuredValues[name]
		attribute, known := attributes[name]
		if !ok || !known {
			continue
		}
		if configuredValue.IsNull() {
			if !searchDatasetAttributeHasDefault(attribute) {
				null, nullDiags := searchDatasetNullOf(ctx, value)
				diags.Append(nullDiags...)
				values[name] = null
			}
			continue
		}
		nested, isNested := attribute.(schema.SingleNestedAttribute)
		plannedObject, plannedOK := value.(types.Object)
		configuredObject, configuredOK := configuredValue.(types.Object)
		if isNested && plannedOK && configuredOK {
			filtered, nestedDiags := searchDatasetConfiguredOnly(ctx, plannedObject, configuredObject, nested.Attributes)
			diags.Append(nestedDiags...)
			values[name] = filtered
		}
	}
	object, objectDiags := types.ObjectValue(planned.AttributeTypes(ctx), values)
	diags.Append(objectDiags...)
	if diags.HasError() {
		return planned, diags
	}
	return object, diags
}

// searchDatasetNullOf returns a null value of the same type as value.
func searchDatasetNullOf(ctx context.Context, value attr.Value) (attr.Value, diag.Diagnostics) {
	var diags diag.Diagnostics
	typ := value.Type(ctx)
	null, err := typ.ValueFromTerraform(ctx, tftypes.NewValue(typ.TerraformType(ctx), nil))
	if err != nil {
		diags.AddError("Invalid Dataset update request", "Could not clear an unconfigured attribute: "+err.Error())
		return value, diags
	}
	return null, diags
}

// searchDatasetAttributeHasDefault reports whether the schema fills the
// attribute from a default, which the request always carried.
func searchDatasetAttributeHasDefault(attribute schema.Attribute) bool {
	switch typed := attribute.(type) {
	case schema.StringAttribute:
		return typed.Default != nil
	case schema.BoolAttribute:
		return typed.Default != nil
	case schema.Int64Attribute:
		return typed.Default != nil
	case schema.Float64Attribute:
		return typed.Default != nil
	case schema.ListAttribute:
		return typed.Default != nil
	case schema.ListNestedAttribute:
		return typed.Default != nil
	case schema.MapAttribute:
		return typed.Default != nil
	case schema.SingleNestedAttribute:
		return typed.Default != nil
	default:
		return false
	}
}
