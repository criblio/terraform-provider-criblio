package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/criblio/terraform-provider-criblio/internal/restclient"
	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// SampleResource manages the metadata and input events of a worker-group data sample.
type SampleResource struct {
	client *restclient.Client
}

// NewSampleResource creates a sample resource.
func NewSampleResource() resource.Resource { return &SampleResource{} }

var (
	_ resource.ResourceWithConfigure      = (*SampleResource)(nil)
	_ resource.ResourceWithImportState    = (*SampleResource)(nil)
	_ resource.ResourceWithValidateConfig = (*SampleResource)(nil)
)

type sampleModel struct {
	GroupID         types.String         `tfsdk:"group_id"`
	ID              types.String         `tfsdk:"id"`
	SampleName      types.String         `tfsdk:"sample_name"`
	Content         jsontypes.Normalized `tfsdk:"content"`
	IsTemplate      types.Bool           `tfsdk:"is_template"`
	TSTemplateField types.String         `tfsdk:"ts_template_field"`
	Description     types.String         `tfsdk:"description"`
	Tags            types.String         `tfsdk:"tags"`
	TTL             types.Float64        `tfsdk:"ttl"`
}

type sampleMetadata struct {
	ID              string   `json:"id"`
	SampleName      string   `json:"sampleName"`
	IsTemplate      bool     `json:"isTemplate"`
	TSTemplateField *string  `json:"tsTemplateField"`
	Description     *string  `json:"description"`
	Tags            *string  `json:"tags"`
	TTL             *float64 `json:"ttl"`
	PipelineID      string   `json:"pipelineId"`
}

func (*SampleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sample"
}

func (*SampleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a worker-group data sample, including datagen templates.",
		Attributes: map[string]schema.Attribute{
			"group_id": schema.StringAttribute{
				Required:      true,
				Description:   "Worker group ID.",
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Cribl-assigned sample ID used by datagen sources.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"sample_name": schema.StringAttribute{
				Required:    true,
				Description: "Sample file name shown in Cribl.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"content": schema.StringAttribute{
				Required:    true,
				CustomType:  jsontypes.NormalizedType{},
				Description: "JSON array of event objects. Terraform stores the configured template in state. Remote content edits are invisible on refresh, and the first apply after import writes the configured events.",
			},
			"is_template": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Make the sample available as a datagen template.",
			},
			"ts_template_field": schema.StringAttribute{Optional: true, Description: "Event field containing the timestamp template."},
			"description":       schema.StringAttribute{Optional: true, Description: "Description of the sample."},
			"tags":              schema.StringAttribute{Optional: true, Description: "Comma-separated tags."},
			"ttl":               schema.Float64Attribute{Optional: true, Description: "Expiration in hours since last use. Omit for a persistent sample."},
		},
	}
}

func (r *SampleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	clients, ok := req.ProviderData.(*ProviderClients)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider configuration", fmt.Sprintf("Expected *ProviderClients, got %T.", req.ProviderData))
		return
	}
	r.client = clients.RC
}

func (*SampleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var content jsontypes.Normalized
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("content"), &content)...)
	if resp.Diagnostics.HasError() || content.IsNull() || content.IsUnknown() {
		return
	}
	var events []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(content.ValueString()), &events); err != nil || len(events) == 0 {
		resp.Diagnostics.AddAttributeError(path.Root("content"), "Invalid sample content", "Provide a non-empty JSON array of event objects.")
		return
	}
	for _, event := range events {
		if event == nil {
			resp.Diagnostics.AddAttributeError(path.Root("content"), "Invalid sample event", "Each event must be a JSON object.")
			return
		}
	}
}

func (m sampleModel) collectionPath() string {
	return "/m/" + url.PathEscape(m.GroupID.ValueString()) + "/system/samples"
}

func (m sampleModel) itemPath() string {
	return m.collectionPath() + "/" + url.PathEscape(m.ID.ValueString())
}

// body carries API-owned metadata forward because PATCH replaces the metadata record.
func (m sampleModel) body(existing map[string]json.RawMessage, sendEvents bool) map[string]any {
	body := make(map[string]any, len(existing)+6)
	for key, value := range existing {
		switch key {
		case "context", "modified", "tsTemplateField", "description", "tags", "ttl":
			continue
		}
		body[key] = value
	}
	body["sampleName"] = m.SampleName.ValueString()
	body["isTemplate"] = m.IsTemplate.ValueBool()
	if !m.TSTemplateField.IsNull() {
		body["tsTemplateField"] = m.TSTemplateField.ValueString()
	}
	if !m.Description.IsNull() {
		body["description"] = m.Description.ValueString()
	}
	if !m.Tags.IsNull() {
		body["tags"] = m.Tags.ValueString()
	}
	if !m.TTL.IsNull() {
		body["ttl"] = m.TTL.ValueFloat64()
	}
	if sendEvents {
		body["context"] = map[string]json.RawMessage{"events": json.RawMessage(m.Content.ValueString())}
	}
	return body
}

func (r *SampleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var model sampleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	item, err := restclient.Post[map[string]any, sampleMetadata](ctx, r.client, model.collectionPath(), model.body(nil, true))
	if err != nil {
		resp.Diagnostics.AddError("Unable to create sample", err.Error())
		return
	}
	if item == nil || item.ID == "" {
		resp.Diagnostics.AddError("Missing sample ID", "Cribl returned no ID for the created sample.")
		return
	}
	model.ID = types.StringValue(item.ID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *SampleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var model sampleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	item, err := restclient.Get[sampleMetadata](ctx, r.client, model.itemPath())
	if restclient.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read sample", err.Error())
		return
	}
	if item == nil || item.ID != model.ID.ValueString() || item.PipelineID != "" {
		resp.Diagnostics.AddError("Unexpected sample metadata", "Expected the requested worker-group sample. Pipeline-scoped samples are unsupported.")
		return
	}
	model.SampleName = types.StringValue(item.SampleName)
	model.Description = types.StringPointerValue(item.Description)
	model.Tags = types.StringPointerValue(item.Tags)
	model.IsTemplate = types.BoolValue(item.IsTemplate)
	model.TSTemplateField = types.StringPointerValue(item.TSTemplateField)
	model.TTL = types.Float64PointerValue(item.TTL)
	// GET /content renders timestamps. Only the last configured content is authoritative.
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *SampleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var model, prior sampleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &model)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	existing, err := restclient.Get[map[string]json.RawMessage](ctx, r.client, model.itemPath())
	if err != nil {
		resp.Diagnostics.AddError("Unable to read sample before update", err.Error())
		return
	}
	if existing == nil {
		resp.Diagnostics.AddError("Missing sample metadata", "Cribl returned an empty sample response.")
		return
	}
	sameContent := false
	if !prior.Content.IsNull() {
		equal, diags := prior.Content.StringSemanticEquals(ctx, model.Content)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		sameContent = equal
	}
	err = restclient.PatchNoResponse(ctx, r.client, model.itemPath(), model.body(*existing, !sameContent))
	if err != nil {
		resp.Diagnostics.AddError("Unable to update sample", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

func (r *SampleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var model sampleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := restclient.Delete(ctx, r.client, model.itemPath()); err != nil && !restclient.IsNotFound(err) {
		resp.Diagnostics.AddError("Unable to delete sample", err.Error())
	}
}

func (*SampleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	var identity struct {
		GroupID string `json:"group_id"`
		ID      string `json:"id"`
	}
	if err := json.Unmarshal([]byte(req.ID), &identity); err != nil || identity.GroupID == "" || identity.ID == "" {
		resp.Diagnostics.AddError("Invalid sample import ID", `Use a JSON object containing the worker group and sample ID, for example {"group_id":"default","id":"abc123"}.`)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("group_id"), identity.GroupID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), identity.ID)...)
}
