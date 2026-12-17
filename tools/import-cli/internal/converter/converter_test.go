package converter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/criblio/terraform-provider-criblio/internal/provider"
	"github.com/criblio/terraform-provider-criblio/internal/restclient"
	importclient "github.com/criblio/terraform-provider-criblio/tools/import-cli/internal/client"
	"github.com/criblio/terraform-provider-criblio/tools/import-cli/internal/hcl"
	"github.com/criblio/terraform-provider-criblio/tools/import-cli/internal/registry"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchSourceExportAuthentication(t *testing.T) {
	entry := registry.Entry{TypeName: "criblio_search_source", ModelTypeName: "SearchSourceResourceModel"}
	for _, tc := range []struct {
		name, auth string
		skip       bool
	}{
		{"bearer", `"authMethodsExt":[{"authType":"token","token":"test"}]`, false},
		{"mixed methods", `"authMethodsExt":[{"authType":"token","token":"test"},{"authType":"basic","password":"private-value"}]`, true},
		{"legacy secret", `"authType":"textSecret","textSecret":"private-value"`, true},
		{"bearer metadata", `"authMethodsExt":[{"authType":"token","token":"test","metadata":[{"name":"env","value":"prod"}]}]`, true},
		{"authoritative empty", `"authMethodsExt":[],"authType":"basic"`, false},
		{"legacy bearer", `"authType":"token","token":"test"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := json.RawMessage(`{"id":"otel","type":"open_telemetry",` + tc.auth + `}`)
			model, err := ConvertRawItemWithIdentifiers(entry, raw, map[string]string{"ID": "otel"})
			if tc.skip {
				require.ErrorContains(t, err, "cannot be represented")
				require.NotContains(t, err.Error(), "private-value")
				require.Nil(t, model)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, model)
		})
	}
}

func TestRefreshFromMethodName(t *testing.T) {
	tests := []struct {
		getMethod string
		want      string
	}{
		{"GetInputByID", "RefreshFromOperationsGetInputByIDResponseBody"},
		{"GetPipelineByID", "RefreshFromOperationsGetPipelineByIDResponseBody"},
		{"GetRoutesByGroupID", "RefreshFromOperationsGetRoutesByGroupIDResponseBody"},
		{"GetSavedJobByID", "RefreshFromOperationsGetSavedJobByIDResponseBody"},
	}
	for _, tt := range tests {
		t.Run(tt.getMethod, func(t *testing.T) {
			got := RefreshFromMethodName(tt.getMethod)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestConvertUsesRESTGetPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v1/m/default/pipelines/p1", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[{"id":"p1","conf":{}}]}`))
	}))
	defer server.Close()

	reg := buildTestRegistry(t)
	e, ok := reg.ByTypeName("criblio_pipeline")
	require.True(t, ok)
	require.NotEmpty(t, e.RESTGetPath)

	client := &importclient.Client{
		REST: restclient.New(restclient.Config{
			BaseURL:     server.URL,
			BearerToken: "mock",
			HTTPClient:  server.Client(),
		}),
	}
	model, err := Convert(context.Background(), client, e, map[string]string{
		"GroupID": "default",
		"ID":      "p1",
	})
	require.NoError(t, err)
	pipeline, ok := model.(*provider.PipelineResourceModel)
	require.True(t, ok)
	assert.Equal(t, "p1", pipeline.ID.ValueString())
	assert.Equal(t, "default", pipeline.GroupID.ValueString())
}

func TestConvertLookupFileUsesWrappedGetItemContent(t *testing.T) {
	const lookupID = "lookup dir/file.csv"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v1/m/default/system/lookups/lookup%20dir%2Ffile.csv", r.URL.EscapedPath())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[{"id":"lookup dir/file.csv","content":"key,value\none,two","description":"from get","mode":"memory","version":"v1"}]}`))
	}))
	defer server.Close()

	reg := buildTestRegistry(t)
	e, ok := reg.ByTypeName("criblio_lookup_file")
	require.True(t, ok)
	require.NotEmpty(t, e.RESTGetPath)

	client := &importclient.Client{
		REST: restclient.New(restclient.Config{
			BaseURL:     server.URL,
			BearerToken: "mock",
			HTTPClient:  server.Client(),
		}),
	}
	model, err := Convert(context.Background(), client, e, map[string]string{
		"GroupID": "default",
		"ID":      lookupID,
	})
	require.NoError(t, err)
	lookup, ok := model.(*provider.LookupFileResourceModel)
	require.True(t, ok)
	assert.Equal(t, lookupID, lookup.ID.ValueString())
	assert.Equal(t, "default", lookup.GroupID.ValueString())
	assert.Equal(t, "key,value\none,two", lookup.Content.ValueString())
	assert.Equal(t, "from get", lookup.Description.ValueString())
	assert.Equal(t, "memory", lookup.Mode.ValueString())
	assert.Equal(t, "v1", lookup.Version.ValueString())
}

func TestConvertFromResponseBody_source(t *testing.T) {
	ctx := context.Background()
	reg := buildTestRegistry(t)
	e, ok := reg.ByTypeName("criblio_source")
	require.True(t, ok, "registry must contain criblio_source")

	body := &struct {
		Items []map[string]any
	}{
		Items: []map[string]any{
			{
				"id":   "test",
				"type": "cribl_http",
				"host": "0.0.0.0",
				"port": 10200,
			},
		},
	}
	model, err := ConvertFromResponseBody(ctx, e, body)
	require.NoError(t, err)
	require.NotNil(t, model)
	// Model should be *SourceResourceModel
	_, ok = model.(*provider.SourceResourceModel)
	assert.True(t, ok, "model should be *SourceResourceModel")
}

func TestConvertRawItemPackUsesTerraformTagsAsJSONFallback(t *testing.T) {
	e := registry.Entry{TypeName: "criblio_pack", ModelTypeName: "PackResourceModel"}
	raw := json.RawMessage(`{
		"id":"sample-pack",
		"author":"Cribl",
		"description":"Sample",
		"displayName":"Sample Pack",
		"minLogStreamVersion":"4.10.0",
		"source":"https://example.test/sample.crbl",
		"version":"1.2.3"
	}`)

	model, err := ConvertRawItemWithIdentifiers(e, raw, map[string]string{"GroupID": "default", "ID": "sample-pack"})
	require.NoError(t, err)
	pack := model.(*provider.PackResourceModel)
	assert.Equal(t, "Cribl", pack.Author.ValueString())
	assert.Equal(t, "Sample", pack.Description.ValueString())
	assert.Equal(t, "Sample Pack", pack.DisplayName.ValueString())
	assert.Equal(t, "4.10.0", pack.MinLogStreamVersion.ValueString())
	assert.Equal(t, "https://example.test/sample.crbl", pack.Source.ValueString())
	assert.Equal(t, "1.2.3", pack.Version.ValueString())
	attrs, err := hcl.ModelToValue(pack, nil)
	require.NoError(t, err)
	assert.Equal(t, "Cribl", attrs["author"].String)
	assert.Equal(t, "Sample Pack", attrs["display_name"].String)
	assert.Equal(t, "4.10.0", attrs["min_log_stream_version"].String)
}

func TestConvertPackCustomTagsPreservesKeys(t *testing.T) {
	entry := registry.Entry{
		TypeName: "criblio_pack", ModelTypeName: "PackResourceModel", RESTGetPath: "/m/{group_id}/packs/{id}",
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/m/default/packs/sample-pack":
			_, err := writer.Write([]byte(`{"items":[{"id":"sample-pack","tags":{"streamtags":["inventory"]}}]}`))
			require.NoError(t, err)
		case "/api/v1/m/default/p/sample-pack/pack/settings":
			_, err := writer.Write([]byte(`{"items":[{"id":"settings","package":{"tags":{"streamtags":["ui-label"],"ManagedByTFE":"TRUE","product_id":"001234","used_for":"non_prod","useCase":["analytics"]}}}]}`))
			require.NoError(t, err)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	client := &importclient.Client{REST: restclient.New(restclient.Config{BaseURL: server.URL, BearerToken: "test"})}
	model, err := Convert(context.Background(), client, entry, map[string]string{"GroupID": "default", "ID": "sample-pack"})
	require.NoError(t, err)
	attrs, err := hcl.ModelToValue(model, nil)
	require.NoError(t, err)
	custom := attrs["tags"].Map
	assert.Equal(t, "TRUE", custom["ManagedByTFE"].String)
	assert.Equal(t, "001234", custom["product_id"].String)
	assert.Equal(t, "non_prod", custom["used_for"].String)
	assert.NotContains(t, custom, "managed_by_tfe")
	assert.NotContains(t, attrs["tags"].Map, "use_case")
	assert.Equal(t, "analytics", attrs["tags"].Map["useCase"].List[0].String)
	assert.Equal(t, "ui-label", attrs["tags"].Map["streamtags"].List[0].String)
	model, err = ConvertRawItemWithIdentifiers(entry, json.RawMessage(`{"id":"sample-pack","tags":{"ManagedByTFE":"true","product_id":"001234","streamtags":["raw-label"]}}`), map[string]string{"GroupID": "default", "ID": "sample-pack"})
	require.NoError(t, err)
	attrs, err = hcl.ModelToValue(model, nil)
	require.NoError(t, err)
	assert.Equal(t, "true", attrs["tags"].Map["ManagedByTFE"].String)
	assert.Equal(t, "001234", attrs["tags"].Map["product_id"].String)
	model, err = ConvertRawItemWithIdentifiers(entry, json.RawMessage(`{"id":"sample-pack","tags":{"Count":9007199254740993,"metadata":{"OwnerName":"team"},"values":["label",true,42]}}`), map[string]string{"GroupID": "default", "ID": "sample-pack"})
	require.NoError(t, err)
	attrs, err = hcl.ModelToValue(model, nil)
	require.NoError(t, err)
	assert.Equal(t, hcl.KindExpression, attrs["tags"].Map["Count"].Kind)
	assert.Equal(t, "9007199254740993", attrs["tags"].Map["Count"].Expr)
	assert.Equal(t, "team", attrs["tags"].Map["metadata"].Map["OwnerName"].String)
	assert.Equal(t, "label", attrs["tags"].Map["values"].List[0].String)
	assert.True(t, attrs["tags"].Map["values"].List[1].Bool)
	assert.Equal(t, "42", attrs["tags"].Map["values"].List[2].Expr)
}

func TestConvertRawGroupPreservesCloudConfiguration(t *testing.T) {
	e := registry.Entry{TypeName: "criblio_group", ModelTypeName: "GroupResourceModel"}
	raw := json.RawMessage(`{
		"id":"cloud-workers",
		"cloud":{"provider":"aws","region":"us-west-2"}
	}`)

	model, err := ConvertRawItemWithIdentifiers(e, raw, map[string]string{"ID": "cloud-workers"})
	require.NoError(t, err)

	attrs, err := hcl.ModelToValue(model, nil)
	require.NoError(t, err)
	cloud, ok := attrs["cloud"]
	require.True(t, ok)
	require.Equal(t, hcl.KindMap, cloud.Kind)
	assert.Equal(t, "aws", cloud.Map["provider"].String)
	assert.Equal(t, "us-west-2", cloud.Map["region"].String)
}

func TestConvertRawItemCollectorKeepsAzureConfiguration(t *testing.T) {
	e := registry.Entry{TypeName: "criblio_collector", ModelTypeName: "CollectorResourceModel"}
	raw := json.RawMessage(`{
		"id":"sitecore-azure",
		"type":"collection",
		"ttl":"4h",
		"collector":{"type":"azure_blob","destructive":false,"encoding":"utf8","conf":{"authType":"manual","containerName":"logs","connectionString":"test","recurse":true,"includeMetadata":true,"includeTags":true,"maxBatchSize":10,"disableTimeFilter":false,"parquetChunkSizeMB":5,"parquetChunkDownloadTimeout":600}},
		"input":{"type":"collection","metadata":[{"name":"source","value":"sitecore"}]},
		"schedule":{"enabled":true}
	}`)

	model, err := ConvertRawItemWithIdentifiers(e, raw, map[string]string{"GroupID": "default", "ID": "sitecore-azure"})
	require.NoError(t, err)
	collector := model.(*provider.CollectorResourceModel)
	require.NotNil(t, collector.InputCollectorAzureBlob)
	assert.False(t, collector.InputCollectorAzureBlob.Collector.IsNull())
	assert.False(t, collector.InputCollectorAzureBlob.Input.IsNull())
	assert.False(t, collector.InputCollectorAzureBlob.Schedule.IsNull())
	attrs, err := hcl.ModelToValue(collector, nil)
	require.NoError(t, err)
	azure := attrs["input_collector_azure_blob"]
	assert.Equal(t, hcl.KindMap, azure.Kind)
	collectorBlock := azure.Map["collector"]
	assert.Equal(t, hcl.KindMap, collectorBlock.Kind)
	assert.False(t, collectorBlock.Map["destructive"].Bool)
	assert.Equal(t, "utf8", collectorBlock.Map["encoding"].String)
	conf := collectorBlock.Map["conf"]
	require.Contains(t, conf.Map, "parquet_chunk_size_mb")
	require.Contains(t, conf.Map, "parquet_chunk_download_timeout")
	assert.True(t, conf.Map["include_metadata"].Bool)
	assert.True(t, conf.Map["include_tags"].Bool)
	assert.False(t, conf.Map["disable_time_filter"].Bool)
	assert.Equal(t, float64(5), conf.Map["parquet_chunk_size_mb"].Number)
	assert.Equal(t, float64(600), conf.Map["parquet_chunk_download_timeout"].Number)
	assert.Equal(t, hcl.KindMap, azure.Map["input"].Kind)
}

func TestConvertPackCollectorPreservesScopeAndVariant(t *testing.T) {
	entry := registry.Entry{TypeName: "criblio_pack_collector", ModelTypeName: "PackCollectorResourceModel"}
	for _, kind := range []string{"rest", "cribl_lake"} {
		t.Run(kind, func(t *testing.T) {
			raw := json.RawMessage(`{"id":"events","type":"collection","collector":{"type":"` + kind + `"},"ttl":"4h"}`)
			model, err := ConvertRawItemWithIdentifiers(entry, raw, map[string]string{"GroupID": "default", "ID": "events", "Pack": "my-pack"})
			require.NoError(t, err)
			attrs, err := hcl.ModelToValue(model, nil)
			require.NoError(t, err)
			assert.Equal(t, "default", attrs["group_id"].String)
			assert.Equal(t, "my-pack", attrs["pack"].String)
			assert.Equal(t, "events", attrs["id"].String)
			variant := attrs["input_collector_"+kind]
			require.Equal(t, hcl.KindMap, variant.Kind)
			assert.Equal(t, kind, variant.Map["collector"].Map["type"].String)
		})
	}
}

func TestConvertFromResponseBody_pipeline(t *testing.T) {
	ctx := context.Background()
	reg := buildTestRegistry(t)
	e, ok := reg.ByTypeName("criblio_pipeline")
	require.True(t, ok, "registry must contain criblio_pipeline")

	body := &struct {
		Items []map[string]any
	}{}
	_, err := ConvertFromResponseBody(ctx, e, body)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "response body has no items")
}

func TestConvertFromResponseBody_unknownModelType(t *testing.T) {
	ctx := context.Background()
	e := registry.Entry{
		TypeName:       "criblio_fake",
		ModelTypeName:  "FakeResourceModel",
		SDKService:     "Inputs",
		GetMethod:      "GetInputByID",
		ImportIDFormat: "id",
	}
	body := &struct {
		Items []map[string]any
	}{}
	_, err := ConvertFromResponseBody(ctx, e, body)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown model type")
	assert.Contains(t, err.Error(), "FakeResourceModel")
}

func TestConvertFromResponseBody_noGetMethod(t *testing.T) {
	ctx := context.Background()
	reg := buildTestRegistry(t)
	e, _ := reg.ByTypeName("criblio_source")
	e.GetMethod = ""

	_, err := ConvertFromResponseBody(ctx, e, &struct {
		Items []map[string]any
	}{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no GetMethod")
}

func TestResourceModelTypes_hasEntriesForSupportedTypes(t *testing.T) {
	types := ResourceModelTypes()
	require.NotEmpty(t, types)
	assert.Contains(t, types, "SourceResourceModel")
	assert.Contains(t, types, "PipelineResourceModel")
	assert.Contains(t, types, "RoutesResourceModel")
}

func TestGeneratedModelTypes_hasOneOfMigrationEntries(t *testing.T) {
	types := GeneratedModelTypes()
	require.NotEmpty(t, types)
	assert.Contains(t, types, "NotificationTargetResourceModel")
	assert.Contains(t, types, "SearchDatasetProviderResourceModel")
}

func TestConvertGeneratedNotificationTargetPopulatesOneOfBlock(t *testing.T) {
	e := registry.Entry{
		TypeName:      "criblio_notification_target",
		ModelTypeName: "NotificationTargetResourceModel",
		GetMethod:     "GetNotificationTargetByID",
	}
	responseBody := struct {
		Items []map[string]any
	}{
		Items: []map[string]any{
			{
				"id":   "slack-1",
				"type": "slack",
			},
		},
	}

	model, err := convertGeneratedModelFromResponseBody(e, reflect.TypeOf((*provider.NotificationTargetResourceModel)(nil)).Elem(), responseBody)
	require.NoError(t, err)

	target, ok := model.(*provider.NotificationTargetResourceModel)
	require.True(t, ok)
	require.NotNil(t, target.SlackTarget)
	assert.Equal(t, "slack-1", target.SlackTarget.ID.ValueString())
	assert.True(t, target.SlackTarget.URL.IsNull())
}

func TestConvertNotificationPreservesCustomTriggerForExport(t *testing.T) {
	e := registry.Entry{
		TypeName: "criblio_notification", ModelTypeName: "NotificationResourceModel", GetMethod: "GetNotificationByID",
	}
	responseBody := struct {
		Items []map[string]any
	}{Items: []map[string]any{{
		"id": "volume-alert", "condition": "search", "group": "default_search",
		"conf": map[string]any{
			"savedQueryId": "daily-volume", "triggerType": "custom", "trigger": "actual < 8000",
		},
	}}}
	model, err := convertGeneratedModelFromResponseBody(e, GeneratedModelTypes()[e.ModelTypeName], responseBody)
	require.NoError(t, err)
	attributes, err := hcl.ModelToValue(model, nil)
	require.NoError(t, err)
	conf := attributes["conf"].Map
	assert.Equal(t, "custom", conf["trigger_type"].String)
	assert.Equal(t, "actual < 8000", conf["trigger"].String)
	output, err := hcl.ResourceBlockBytes(e.TypeName, "volume_alert", attributes, nil)
	require.NoError(t, err)
	require.NoError(t, hcl.ParseHCL(output, "notification.tf"))
	assert.Contains(t, string(output), `"actual < 8000"`)
}

func TestObjectListValue(t *testing.T) {
	value, err := objectListValue(json.RawMessage(`[{"name":"val","type":"number"}]`))
	require.NoError(t, err)
	require.False(t, value.IsNull())
	require.False(t, value.IsUnknown())

	var args []provider.GlobalVarArgsModel
	diags := value.ElementsAs(context.Background(), &args, false)
	require.False(t, diags.HasError(), diags)
	require.Len(t, args, 1)
	assert.Equal(t, "val", args[0].Name.ValueString())
	assert.Equal(t, "number", args[0].Type.ValueString())
	assert.Equal(t, types.ObjectType{AttrTypes: provider.GlobalVarArgsAttrTypes()}, value.ElementType(context.Background()))
}

func TestObjectListValueNormalizesAPIKeysToTerraformNames(t *testing.T) {
	value, err := objectListValue(json.RawMessage(`[{
		"name": "test",
		"eventBreakerRegex": "/[\\n\\r]+/",
		"maxEventBytes": 51200,
		"parserEnabled": false,
		"shouldUseDataRaw": false,
		"timestampAnchorRegex": "/^/",
		"timestamp": {
			"type": "auto",
			"length": 150
		}
	}]`))
	require.NoError(t, err)

	elementType, ok := value.ElementType(context.Background()).(types.ObjectType)
	require.True(t, ok)
	assert.Contains(t, elementType.AttrTypes, "event_breaker_regex")
	assert.Contains(t, elementType.AttrTypes, "max_event_bytes")
	assert.Contains(t, elementType.AttrTypes, "parser_enabled")
	assert.Contains(t, elementType.AttrTypes, "should_use_data_raw")
	assert.Contains(t, elementType.AttrTypes, "timestamp_anchor_regex")
	assert.NotContains(t, elementType.AttrTypes, "eventBreakerRegex")
	assert.NotContains(t, elementType.AttrTypes, "timestampAnchorRegex")

	first := value.Elements()[0].(types.Object)
	attrs := first.Attributes()
	assert.Contains(t, attrs, "timestamp_anchor_regex")
	timestamp := attrs["timestamp"].(types.Object)
	assert.Contains(t, timestamp.Attributes(), "type")
	assert.Contains(t, timestamp.Attributes(), "length")
}

func TestConvertGeneratedEventBreakerRulesetKeepsTypedEmptyRules(t *testing.T) {
	e := registry.Entry{
		TypeName:      "criblio_event_breaker_ruleset",
		ModelTypeName: "EventBreakerRulesetResourceModel",
		GetMethod:     "GetEventBreakerRulesetByID",
	}
	responseBody := struct {
		Items []map[string]any
	}{
		Items: []map[string]any{
			{
				"id":      "empty-rules",
				"groupId": "default",
				"rules":   []any{},
			},
		},
	}

	model, err := convertGeneratedModelFromResponseBody(e, reflect.TypeOf((*provider.EventBreakerRulesetResourceModel)(nil)).Elem(), responseBody)
	require.NoError(t, err)

	eventBreaker, ok := model.(*provider.EventBreakerRulesetResourceModel)
	require.True(t, ok)
	require.False(t, eventBreaker.Rules.IsNull())
	require.False(t, eventBreaker.Rules.IsUnknown())
	assert.Equal(t, types.ObjectType{AttrTypes: provider.EventBreakerRulesetRulesAttrTypes()}, eventBreaker.Rules.ElementType(context.Background()))
	assert.Empty(t, eventBreaker.Rules.Elements())
}

// TestConvertFromResponseBody_destination verifies the correct RefreshFrom* method is invoked
// for another resource type (GetOutputByID -> RefreshFromOperationsGetOutputByIDResponseBody).
func TestConvertFromResponseBody_destination(t *testing.T) {
	ctx := context.Background()
	reg := buildTestRegistry(t)
	e, ok := reg.ByTypeName("criblio_destination")
	require.True(t, ok, "registry must contain criblio_destination")

	body := &struct {
		Items []map[string]any
	}{
		Items: []map[string]any{
			{
				"id":   "test",
				"type": "devnull",
			},
		},
	}
	model, err := ConvertFromResponseBody(ctx, e, body)
	require.NoError(t, err)
	require.NotNil(t, model)
	_, ok = model.(*provider.DestinationResourceModel)
	assert.True(t, ok, "model should be *DestinationResourceModel")
}

func TestConvertFromResponseBody_certificateGeneratedModel(t *testing.T) {
	ctx := context.Background()
	reg := buildTestRegistry(t)
	e, ok := reg.ByTypeName("criblio_certificate")
	require.True(t, ok, "registry must contain criblio_certificate")

	body := &struct {
		Items []struct {
			ID          string   `json:"id,omitempty"`
			Cert        string   `json:"cert,omitempty"`
			Description string   `json:"description,omitempty"`
			InUse       []string `json:"inUse,omitempty"`
		} `json:"items"`
	}{
		Items: []struct {
			ID          string   `json:"id,omitempty"`
			Cert        string   `json:"cert,omitempty"`
			Description string   `json:"description,omitempty"`
			InUse       []string `json:"inUse,omitempty"`
		}{
			{
				ID:          "my-cert",
				Cert:        "cert-body",
				Description: "generated certificate",
				InUse:       []string{},
			},
		},
	}
	model, err := ConvertFromResponseBodyWithIdentifiers(ctx, e, body, map[string]string{
		"GroupID": "default",
		"ID":      "my-cert",
	})
	require.NoError(t, err)
	require.NotNil(t, model)

	cert, ok := model.(*provider.CertificateResourceModel)
	require.True(t, ok, "model should be *CertificateResourceModel")
	assert.Equal(t, "default", cert.GroupID.ValueString())
	assert.Equal(t, "my-cert", cert.ID.ValueString())
	assert.Equal(t, "generated certificate", cert.Description.ValueString())
	assert.Empty(t, cert.InUse)
}

func TestConvertFromResponseBody_schemaGeneratedModelNormalizedJSON(t *testing.T) {
	ctx := context.Background()
	e := registry.Entry{
		TypeName:       "criblio_schema",
		ModelTypeName:  "SchemaResourceModel",
		GetMethod:      "GetLibSchemasByID",
		ImportIDFormat: "json:group_id,id",
	}
	body := &struct {
		Items []struct {
			Description string         `json:"description,omitempty"`
			ID          string         `json:"id,omitempty"`
			Schema      map[string]any `json:"schema,omitempty"`
		} `json:"items"`
	}{
		Items: []struct {
			Description string         `json:"description,omitempty"`
			ID          string         `json:"id,omitempty"`
			Schema      map[string]any `json:"schema,omitempty"`
		}{
			{
				Description: "schema from API",
				ID:          "my-schema",
				Schema: map[string]any{
					"type":       "object",
					"properties": map[string]any{"message": map[string]any{"type": "string"}},
				},
			},
		},
	}

	model, err := ConvertFromResponseBodyWithIdentifiers(ctx, e, body, map[string]string{
		"GroupID": "default",
		"ID":      "my-schema",
	})
	require.NoError(t, err)

	schemaModel, ok := model.(*provider.SchemaResourceModel)
	require.True(t, ok, "model should be *SchemaResourceModel")
	assert.Equal(t, "default", schemaModel.GroupID.ValueString())
	assert.Equal(t, "my-schema", schemaModel.ID.ValueString())
	require.False(t, schemaModel.Schema.IsNull())
	assert.Contains(t, schemaModel.Schema.ValueString(), `"type":"object"`)
}

func TestConvertFromResponseBodyWithIdentifiers_injects_required_fields(t *testing.T) {
	ctx := context.Background()
	reg := buildTestRegistry(t)
	e, ok := reg.ByTypeName("criblio_source")
	require.True(t, ok)

	body := &struct {
		Items []map[string]any
	}{
		Items: []map[string]any{
			{
				"id":   "test",
				"type": "cribl_http",
				"host": "0.0.0.0",
				"port": 10200,
			},
		},
	}
	identifiers := map[string]string{"GroupID": "default", "ID": "input-hec-1"}
	model, err := ConvertFromResponseBodyWithIdentifiers(ctx, e, body, identifiers)
	require.NoError(t, err)
	require.NotNil(t, model)
	src, ok := model.(*provider.SourceResourceModel)
	require.True(t, ok)
	assert.Equal(t, "default", src.GroupID.ValueString(), "group_id must be set for valid Terraform model")
	assert.Equal(t, "input-hec-1", src.ID.ValueString(), "id must be set for valid Terraform model")
}

func TestConvertFromResponseBodyWithIdentifiers_nil_identifiers_ok(t *testing.T) {
	ctx := context.Background()
	reg := buildTestRegistry(t)
	e, _ := reg.ByTypeName("criblio_source")
	body := &struct {
		Items []map[string]any
	}{
		Items: []map[string]any{
			{
				"id":   "test",
				"type": "cribl_http",
				"host": "0.0.0.0",
				"port": 10200,
			},
		},
	}
	model, err := ConvertFromResponseBodyWithIdentifiers(ctx, e, body, nil)
	require.NoError(t, err)
	require.NotNil(t, model)
	// No panic; identifiers simply not set
}

func buildTestRegistry(t *testing.T) *registry.Registry {
	t.Helper()
	ctx := context.Background()
	p := provider.New("test")()
	constructors := p.Resources(ctx)
	reg, err := registry.NewFromResources(ctx, constructors, registry.MetadataFromProvider(), nil, OneOfBlockNamesFromModel)
	require.NoError(t, err)
	return reg
}
