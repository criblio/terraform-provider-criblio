package provider

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// searchDashboardManagedResource wraps the generated SearchDashboardResource to keep dashboard
// element config values valid JSON (https://github.com/criblio/terraform-provider-criblio/issues/270).
//
// Each config value is a jsontypes.Normalized, but the API returns plain strings bare
// ("counter.single", ""). The generated conversion stores such strings unquoted, which breaks the
// framework's semantic equality check ("invalid character 'c' looking for beginning of value",
// "EOF"). The wrapper JSON-encodes those strings after every API write into state, and a state
// upgrade (schema version 0 -> 1) repairs values already stored by earlier provider versions, which
// would otherwise fail on refresh, because semantic equality parses the prior value as well.
type searchDashboardManagedResource struct{ SearchDashboardResource }

var _ resource.Resource = &searchDashboardManagedResource{}
var _ resource.ResourceWithConfigure = &searchDashboardManagedResource{}
var _ resource.ResourceWithImportState = &searchDashboardManagedResource{}
var _ resource.ResourceWithUpgradeState = &searchDashboardManagedResource{}

const searchDashboardSchemaVersion = 1

func newSearchDashboardManagedResource() resource.Resource {
	return &searchDashboardManagedResource{}
}

func (r *searchDashboardManagedResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	r.SearchDashboardResource.Schema(ctx, req, resp)
	resp.Schema.Version = searchDashboardSchemaVersion
}

func (r *searchDashboardManagedResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.SearchDashboardResource.Create(ctx, req, resp)
	resp.Diagnostics.Append(repairSearchDashboardConfigState(&resp.State)...)
}

func (r *searchDashboardManagedResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	r.SearchDashboardResource.Read(ctx, req, resp)
	resp.Diagnostics.Append(repairSearchDashboardConfigState(&resp.State)...)
}

func (r *searchDashboardManagedResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.SearchDashboardResource.Update(ctx, req, resp)
	resp.Diagnostics.Append(repairSearchDashboardConfigState(&resp.State)...)
}

func (r *searchDashboardManagedResource) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	var schemaResp resource.SchemaResponse
	r.SearchDashboardResource.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	priorSchema := schemaResp.Schema
	priorSchema.Version = 0
	return map[int64]resource.StateUpgrader{
		// Version 0 has the same shape; only config values may hold bare (non-JSON) strings.
		0: {
			PriorSchema: &priorSchema,
			StateUpgrader: func(_ context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
				if req.State == nil {
					return
				}
				repaired, err := repairSearchDashboardConfigValues(req.State.Raw)
				if err != nil {
					resp.Diagnostics.AddError("Unable to upgrade search dashboard state", err.Error())
					return
				}
				resp.State.Raw = repaired
			},
		},
	}
}

// repairSearchDashboardConfigState rewrites state in place after the generated CRUD has set it.
func repairSearchDashboardConfigState(state *tfsdk.State) diag.Diagnostics {
	var diags diag.Diagnostics
	if state == nil || state.Raw.IsNull() || !state.Raw.IsKnown() {
		return diags
	}
	repaired, err := repairSearchDashboardConfigValues(state.Raw)
	if err != nil {
		diags.AddError("Unable to normalize search dashboard config", err.Error())
		return diags
	}
	state.Raw = repaired
	return diags
}

// repairSearchDashboardConfigValues JSON-encodes every element config value that is not already
// valid JSON. Values that are valid JSON, including JSON-encoded strings, are left untouched.
func repairSearchDashboardConfigValues(value tftypes.Value) (tftypes.Value, error) {
	return tftypes.Transform(value, func(path *tftypes.AttributePath, v tftypes.Value) (tftypes.Value, error) {
		if !isSearchDashboardConfigValuePath(path) || !v.Type().Is(tftypes.String) || !v.IsKnown() || v.IsNull() {
			return v, nil
		}
		var raw string
		if err := v.As(&raw); err != nil {
			return v, err
		}
		if json.Valid([]byte(raw)) {
			return v, nil
		}
		encoded, err := json.Marshal(raw)
		if err != nil {
			return v, err
		}
		return tftypes.NewValue(tftypes.String, string(encoded)), nil
	})
}

// isSearchDashboardConfigValuePath matches elements[*].<element kind>.config[<key>]. Every "config"
// attribute in the dashboard schema is a map of jsontypes.Normalized.
func isSearchDashboardConfigValuePath(path *tftypes.AttributePath) bool {
	steps := path.Steps()
	if len(steps) < 2 {
		return false
	}
	if _, ok := steps[len(steps)-1].(tftypes.ElementKeyString); !ok {
		return false
	}
	name, ok := steps[len(steps)-2].(tftypes.AttributeName)
	return ok && name == "config"
}
