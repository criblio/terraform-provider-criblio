package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/criblio/terraform-provider-criblio/tools/codegen/parser"
)

func TestMonitorReviewGeneration(t *testing.T) {
	definition := parser.ResourceDef{
		Name: "monitor", StructName: "Monitor", TypeName: "criblio_monitor", ListStructName: "Monitors",
		OneOfVariants: []parser.OneOfVariantDef{
			{TerraformName: "metadata", GoName: "Metadata", ModelName: "MetadataModel", NestUnder: "metadata", MapElementType: "string", RequestField: true},
			{TerraformName: "notification", GoName: "Notification", ModelName: "NotificationModel", NestUnder: "notification", DiscriminatorField: "type", DiscriminatorValue: "policy", RequestField: true},
			{TerraformName: "inherited", GoName: "Inherited", ModelName: "InheritedModel", NestUnder: "notification", DiscriminatorField: "type", RequestField: true,
				Fields: []parser.FieldDef{{APIName: "$configRefs", TerraformName: "config_refs", GoName: "ConfigRefs", Type: "array", ElementType: "string", Required: true}}},
		},
	}
	types := renderTemplate(t, "types", definition)
	assertContains(t, types, "type MetadataModel map[string]types.String")
	assertContains(t, types, `MonitorOneOfMapMatches(nested, "string")`)
	assertContains(t, types, `case "":`)
	assertContains(t, types, `m.Inherited.unmarshalPayload(nested)`)
	assertContains(t, renderTemplate(t, "resource", definition), `"metadata": schema.MapAttribute{`)
	assertContains(t, renderTemplate(t, "data_source", definition), `"metadata": schema.MapAttribute{`)
	assertContains(t, renderTemplate(t, "list_data_source", definition), "types.MapNull(types.StringType)")
	assertContains(t, renderTemplate(t, "resource", definition), "model = *apiModel")
}

func TestRequiredUnionConfigValidators(t *testing.T) {
	definition := parser.ResourceDef{
		StructName: "Monitor", TypeName: "criblio_monitor", ValidateRequiredUnions: true,
		OneOfVariants: []parser.OneOfVariantDef{
			{TerraformName: "inline", NestUnder: "config", ParentRequired: true, RequestField: true},
			{TerraformName: "inherited", NestUnder: "config", ParentRequired: true, RequestField: true},
			{TerraformName: "optional", NestUnder: "optionalConfig", RequestField: true},
		},
	}
	content := renderTemplate(t, "resource", definition)
	if !strings.Contains(content, `resourcevalidator.ExactlyOneOf(path.MatchRoot("inline"), path.MatchRoot("inherited"),`) {
		t.Fatal("required union must validate exactly one configured branch")
	}
	if strings.Contains(content, `resourcevalidator.ExactlyOneOf(path.MatchRoot("optional")`) {
		t.Fatal("optional union must not require configuration")
	}
	if !strings.Contains(docSchema(definition), "Exactly one of `inline`, `inherited` must be configured for `config`.") {
		t.Fatal("documentation must explain required union configuration")
	}
	definition.ValidateRequiredUnions = false
	if strings.Contains(renderTemplate(t, "resource", definition), "ConfigValidators") {
		t.Fatal("existing resources must not gain required-union validation without the annotation")
	}
}

func TestSearchDatasetIntelligenceGeneration(t *testing.T) {
	id := parser.FieldDef{APIName: "datasetId", TerraformName: "dataset_id", GoName: "DatasetID", Type: "string", Required: true, ForceNew: true, PathParam: true}
	definition := parser.ResourceDef{
		Name: "SearchDatasetIntelligence", StructName: "SearchDatasetIntelligence", TypeName: "criblio_search_dataset_intelligence",
		Fields: []parser.FieldDef{id},
		Create: parser.OperationDef{Method: "POST", Path: "/ai/settings/dataset-intelligence/{datasetId}", PathParams: []parser.FieldDef{id}},
		Read:   parser.OperationDef{Method: "GET", Path: "/ai/settings/dataset-intelligence/{datasetId}", PathParams: []parser.FieldDef{id}},
		Delete: parser.OperationDef{Method: "DELETE", Path: "/ai/settings/dataset-intelligence/{datasetId}", PathParams: []parser.FieldDef{id}},
	}
	client := renderTemplate(t, "client", definition)
	assertContains(t, client, "restclient.Post[map[string]any, SearchDatasetIntelligenceModel]")
	assertContains(t, client, "map[string]any{}")
	assertContains(t, client, "return a.Read(ctx, model)")
	assertNotContains(t, client, "restclient.Patch")
	assertNotContains(t, client, `a.client, "", model`)
	resource := renderTemplate(t, "resource", definition)
	assertContains(t, resource, `path.Root("dataset_id")`)
	assertContains(t, resource, "*state = *api")
	assertNotContains(t, resource, "No import state operation")
	test := renderTemplate(t, "test", definition)
	assertContains(t, test, "CRIBL_TEST_DATASET_ID")
	assertContains(t, test, `datasetID = "cribl_edge_logs"`)
	assertContains(t, test, `if os.Getenv("DEPLOYMENT") == "onprem"`)
	assertNotContains(t, test, "CRIBL_TEST_DATASET_ID must")
}

func TestNotificationTemplateFixedEngineRouting(t *testing.T) {
	engine := parser.FieldDef{APIName: "engine", TerraformName: "engine", GoName: "Engine", QueryParam: true, FixedValue: "handlebars"}
	id := parser.FieldDef{APIName: "id", TerraformName: "id", GoName: "ID", PathParam: true}
	definition := parser.ResourceDef{
		StructName: "NotificationTemplate", ListStructName: "NotificationTemplates",
		Create: parser.OperationDef{Path: "/notification-templates", QueryParams: []parser.FieldDef{engine}},
		Read:   parser.OperationDef{Path: "/notification-templates/{id}", PathParams: []parser.FieldDef{id}, QueryParams: []parser.FieldDef{engine}},
		Update: parser.OperationDef{Path: "/notification-templates/{id}", PathParams: []parser.FieldDef{id}, QueryParams: []parser.FieldDef{engine}, ReadAfterWrite: true},
		Delete: parser.OperationDef{Path: "/notification-templates/{id}", PathParams: []parser.FieldDef{id}, QueryParams: []parser.FieldDef{engine}},
		List:   parser.OperationDef{Path: "/notification-templates", QueryParams: []parser.FieldDef{engine}},
	}
	client := renderTemplate(t, "client", definition)
	assertContains(t, client, `url.QueryEscape("handlebars")`)
	assertNotContains(t, client, "model.Engine")
	assertContains(t, client, "body, err := model.updateBody()")
	list := renderTemplate(t, "list_data_source", definition)
	assertContains(t, list, `url.QueryEscape("handlebars")`)
	assertNotContains(t, list, "Engine types.String")
	assertNotContains(t, list, `"engine": schema.StringAttribute`)
	test := renderTemplate(t, "test", definition)
	assertContains(t, test, "func TestNotificationTemplate(t *testing.T)")
	assertContains(t, test, `if os.Getenv("DEPLOYMENT") == "onprem"`)
}

func TestLicensedDataSourceAcceptanceOnPremSkips(t *testing.T) {
	for _, test := range []struct {
		name   string
		reason string
	}{
		{"MappingRuleset", "The on-prem acceptance fixture license does not enable Worker Group mappings"},
		{"Project", "The on-prem acceptance fixture license does not enable enterprise Projects"},
		{"ProjectPipeline", "The on-prem acceptance fixture license does not enable enterprise Projects"},
		{"Notification", "The on-prem acceptance fixture license prohibits notifications"},
		{"NotificationTarget", "The on-prem acceptance fixture license prohibits notifications"},
		{"NotificationPolicy", "The on-prem acceptance fixture does not enable V2 Notifications"},
		{"NotificationTemplate", "The on-prem acceptance fixture does not enable V2 Notifications"},
	} {
		t.Run(test.name, func(t *testing.T) {
			content := renderTemplate(t, "data_source_test", parser.ResourceDef{StructName: test.name})
			assertContains(t, content, `"os"`)
			assertContains(t, content, `if os.Getenv("DEPLOYMENT") == "onprem"`)
			skip := `t.Skip("` + test.reason + `")`
			assertContains(t, content, skip)
			if strings.Index(content, skip) > strings.Index(content, "resource.ParallelTest(") {
				t.Fatal("on-prem skip must precede Terraform and API operations")
			}
		})
	}
	// These list APIs can read existing Stream scopes even when their resource
	// tests use Search scopes, install Cloud packs, or need a custom rule library.
	for _, name := range []string{
		"Key", "Grok", "GuardRule", "ParserLibEntry", "LookupFile", "CustomBannerDiscovery", "GroupDiscovery",
		"PackBreakers", "PackCollector", "PackDestination", "PackLookups", "PackPipeline", "PackRoutes", "PackSource", "PackVars",
	} {
		t.Run(name, func(t *testing.T) {
			content := renderTemplate(t, "data_source_test", parser.ResourceDef{StructName: name})
			assertNotContains(t, content, `os.Getenv("DEPLOYMENT")`)
			assertNotContains(t, content, "t.Skip(")
			assertContains(t, content, "resource.ParallelTest(t, resource.TestCase{")
		})
	}
}

func TestAPINameOverridesPreservesAcronyms(t *testing.T) {
	resource := parser.ResourceDef{Fields: []parser.FieldDef{{
		APIName:       "collector",
		TerraformName: "collector",
		Fields: []parser.FieldDef{{
			APIName:       "parquetChunkSizeMB",
			TerraformName: "parquet_chunk_size_mb",
		}},
	}}}

	overrides := apiNameOverrides(resource)
	if len(overrides) != 1 {
		t.Fatalf("apiNameOverrides returned %d entries, want 1", len(overrides))
	}
	if overrides[0].APIName != "parquetChunkSizeMB" {
		t.Fatalf("API name = %q, want parquetChunkSizeMB", overrides[0].APIName)
	}
}

func TestSearchDashboardExampleIncludesMetricQuery(t *testing.T) {
	resource := parser.ResourceDef{TypeName: "criblio_search_dashboard"}
	example := exampleUsage(resource)
	for _, expected := range []string{
		"search_query_metric", "customerMetricsPromql", "step_strategy", "builder", "variant",
	} {
		if !strings.Contains(example, expected) {
			t.Errorf("dashboard example is missing %s", expected)
		}
	}
}

func TestRendererHonorsCodegenIgnore(t *testing.T) {
	resources := parseFixture(t)
	ignored, err := readIgnoreFile(filepath.Join("testdata", ".codegen-ignore"))
	if err != nil {
		t.Fatalf("readIgnoreFile returned error: %v", err)
	}
	dir := t.TempDir()
	files, err := newRenderer(dir, ignored).render([]parser.ResourceDef{resourceByName(t, resources, "certificate")})
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}

	if !hasSkipped(files, filepath.Join(dir, "internal/provider/certificate_resource.go")) {
		t.Fatalf("resource output was not skipped")
	}
	if _, err := os.Stat(filepath.Join(dir, "internal/provider/certificate_resource.go")); !os.IsNotExist(err) {
		t.Fatalf("ignored resource file exists or stat returned unexpected error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "internal/provider/certificate_types.go")); err != nil {
		t.Fatalf("types output missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "tests/acceptance/certificate_test.go")); err != nil {
		t.Fatalf("acceptance test output missing: %v", err)
	}
	if hasSkipped(files, filepath.Join(dir, "tests/acceptance/certificate_test.go")) {
		t.Fatalf("acceptance test output should not be skipped by the ignore fixture")
	}
}

func TestRendererSkipsCustomAcceptanceTests(t *testing.T) {
	resources := parseFixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "tests/acceptance/certificate_test.go")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("create acceptance test directory: %v", err)
	}
	content := []byte("package tests\n\nfunc TestCustomCertificate(t *testing.T) {}\n")
	if err := os.WriteFile(path, content, 0644); err != nil {
		t.Fatalf("write custom acceptance test: %v", err)
	}

	files, err := newRenderer(dir, ignoreSet{}).render([]parser.ResourceDef{resourceByName(t, resources, "certificate")})
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}

	if !hasSkipped(files, path) {
		t.Fatalf("custom acceptance test output was not skipped")
	}
	dataSourcePath := filepath.Join(dir, "tests/acceptance/certificate_data_source_test.go")
	if hasSkipped(files, dataSourcePath) {
		t.Fatalf("resource-backed data source acceptance test should not be skipped because it should not be rendered")
	}
	if _, err := os.Stat(dataSourcePath); !os.IsNotExist(err) {
		t.Fatalf("resource-backed data source acceptance test should not be generated: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read custom acceptance test: %v", err)
	}
	if string(got) != string(content) {
		t.Fatalf("custom acceptance test was overwritten")
	}
}

func TestRendererOverwritesGeneratedAcceptanceTests(t *testing.T) {
	resources := parseFixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "tests/acceptance/certificate_test.go")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("create acceptance test directory: %v", err)
	}
	content := []byte("// " + generatedHeader + "\n\npackage tests\n")
	if err := os.WriteFile(path, content, 0644); err != nil {
		t.Fatalf("write generated acceptance test: %v", err)
	}

	files, err := newRenderer(dir, ignoreSet{}).render([]parser.ResourceDef{resourceByName(t, resources, "certificate")})
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}

	if hasSkipped(files, path) {
		t.Fatalf("generated acceptance test output should not be skipped")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read generated acceptance test: %v", err)
	}
	if !strings.Contains(string(got), generatedHeader) {
		t.Fatalf("generated acceptance test header missing")
	}
	if string(got) == string(content) {
		t.Fatalf("generated acceptance test was not overwritten")
	}
}

func TestRendererRemovesStaleGeneratedDataSourceAcceptanceTests(t *testing.T) {
	dir := t.TempDir()
	stalePath := filepath.Join(dir, "tests/acceptance/certificate_data_source_test.go")
	customPath := filepath.Join(dir, "tests/acceptance/custom_data_source_test.go")
	if err := os.MkdirAll(filepath.Dir(stalePath), 0755); err != nil {
		t.Fatalf("create acceptance test directory: %v", err)
	}
	staleContent := []byte("// " + generatedHeader + "\n\npackage tests\n")
	if err := os.WriteFile(stalePath, staleContent, 0644); err != nil {
		t.Fatalf("write stale data source test: %v", err)
	}
	customContent := []byte("package tests\n\nfunc TestCustomDataSource(t *testing.T) {}\n")
	if err := os.WriteFile(customPath, customContent, 0644); err != nil {
		t.Fatalf("write custom data source test: %v", err)
	}

	resource := parser.ResourceDef{
		Name:           "SystemInfo",
		FileStem:       "system_info",
		StructName:     "SystemInfo",
		ListFileStem:   "system_info",
		ListStructName: "SystemInfo",
		ListTypeName:   "criblio_system_info",
		List: parser.OperationDef{
			Path:       "/m/{groupId}/system/info",
			PathParams: []parser.FieldDef{{TerraformName: "group_id", GoName: "GroupID", PathParam: true}},
		},
	}
	if _, err := newRenderer(dir, ignoreSet{}).render([]parser.ResourceDef{resource}); err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Fatalf("stale generated data source test exists or stat returned unexpected error: %v", err)
	}
	if _, err := os.Stat(customPath); err != nil {
		t.Fatalf("custom data source test should remain: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "tests/acceptance/system_info_data_source_test.go")); err != nil {
		t.Fatalf("expected data source acceptance test missing: %v", err)
	}
}

func TestRendererGeneratesStandaloneListDataSourceAcceptanceTests(t *testing.T) {
	dir := t.TempDir()
	resource := parser.ResourceDef{
		Name:           "SystemInfo",
		FileStem:       "system_info",
		StructName:     "SystemInfo",
		ListFileStem:   "system_info",
		ListStructName: "SystemInfo",
		ListTypeName:   "criblio_system_info",
		List: parser.OperationDef{
			Path:       "/m/{groupId}/system/info",
			PathParams: []parser.FieldDef{{TerraformName: "group_id", GoName: "GroupID", PathParam: true}},
		},
	}

	files, err := newRenderer(dir, ignoreSet{}).render([]parser.ResourceDef{resource})
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "tests/acceptance/system_info_data_source_test.go")); err != nil {
		t.Fatalf("standalone data source acceptance test output missing: %v", err)
	}
	if hasSkipped(files, filepath.Join(dir, "tests/acceptance/system_info_data_source_test.go")) {
		t.Fatalf("standalone data source acceptance test should not be skipped")
	}
	content, err := os.ReadFile(filepath.Join(dir, "tests/acceptance/system_info_data_source_test.go"))
	if err != nil {
		t.Fatalf("read standalone data source acceptance test: %v", err)
	}
	assertContains(t, string(content), `data "criblio_system_info" "all"`)
	assertContains(t, string(content), `testCheckListDataSourceHasItems("data.criblio_system_info.all")`)
	assertContains(t, string(content), `if os.Getenv("DEPLOYMENT") == "onprem"`)
	assertNotContains(t, string(content), `resource "`)
	assertNotContains(t, string(content), `depends_on`)
}

func TestRendererGeneratesListOnlyDataSourceAcceptanceTests(t *testing.T) {
	dir := t.TempDir()
	resource := parser.ResourceDef{
		Name:           "Thing",
		FileStem:       "thing",
		StructName:     "Thing",
		ListFileStem:   "things",
		ListStructName: "Things",
		ListTypeName:   "criblio_things",
		List: parser.OperationDef{
			Path:       "/m/{groupId}/things",
			PathParams: []parser.FieldDef{{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID", PathParam: true}},
		},
	}
	files, err := newRenderer(dir, ignoreSet{}).render([]parser.ResourceDef{resource})
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}

	path := filepath.Join(dir, "tests/acceptance/thing_data_source_test.go")
	if hasSkipped(files, path) {
		t.Fatalf("standalone data source acceptance test should be rendered")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read standalone data source acceptance test: %v", err)
	}
	assertContains(t, string(content), `data "criblio_things" "all"`)
	assertContains(t, string(content), `resource.TestCheckResourceAttrSet("data.criblio_things.all", "items.#")`)
	assertNotContains(t, string(content), `resource "`)
	assertNotContains(t, string(content), `"by_id"`)
}

func TestRenderedSnippets(t *testing.T) {
	resources := parseFixture(t)
	certificate := resourceByName(t, resources, "certificate")
	resourceContent := renderTemplate(t, "resource", certificate)
	assertContains(t, resourceContent, "applyCertificateAPIToState(apiModel, &model, true, false)")
	assertContains(t, resourceContent, "applyCertificateAPIToState(apiModel, &model, true, isCertificateImportState(&model))")
	assertContains(t, resourceContent, "apiModel, err := r.api.Read(ctx, model)")
	assertContains(t, resourceContent, "applyCertificateAPIToState(apiModel, &model, true, true)")
	assertContains(t, resourceContent, "if !preserveInputs || (fillMissingInputs && (state.Cert.IsNull() || state.Cert.IsUnknown()))")
	assertContains(t, resourceContent, "api.DisplayName.IsNull()")
	assertContains(t, resourceContent, "if !api.InUse.IsNull() && !api.InUse.IsUnknown()")
	assertContains(t, resourceContent, "stringFromAPIOrPrior(api.Passphrase.ValueString(), state.Passphrase)")
	assertContains(t, resourceContent, "stringplanmodifier.RequiresReplaceIfConfigured()")
	assertContains(t, resourceContent, "custom_stringplanmodifier.SuppressDiff(custom_stringplanmodifier.ExplicitSuppress)")
	assertContains(t, resourceContent, "custom_listplanmodifier.SuppressDiff(custom_listplanmodifier.ExplicitSuppress)")
	assertContains(t, resourceContent, "custom_objectplanmodifier.SuppressDiff(custom_objectplanmodifier.ExplicitSuppress)")
	assertContains(t, resourceContent, "state.InUse = types.ListValueMust(types.StringType, nil)")
	assertContains(t, resourceContent, "if elementType := state.InUse.ElementType(context.Background()); elementType == nil")
	assertContains(t, resourceContent, "state.Args = types.ListNull(types.ObjectType{AttrTypes: CertificateArgsAttrTypes()})")
	assertContains(t, resourceContent, "state.Args = types.ListValueMust(types.ObjectType{AttrTypes: CertificateArgsAttrTypes()}, nil)")
	assertContains(t, resourceContent, "len(state.Args.Elements()) == 0")
	assertContains(t, resourceContent, "clients, ok := req.ProviderData.(*ProviderClients)")
	assertContains(t, resourceContent, "r.client = clients.RC")
	assertContains(t, resourceContent, `json:"group_id"`)
	assertContains(t, resourceContent, `path.Root("group_id")`)
	assertNotContains(t, resourceContent, "legacy_")
	assertNotContains(t, resourceContent, "internal/"+"sdk")

	clientContent := renderTemplate(t, "client", certificate)
	assertContains(t, clientContent, "return deleteCertificateSoft(ctx, a.client, model)")

	typesContent := renderTemplate(t, "types", certificate)
	assertContains(t, typesContent, "Conf jsontypes.Normalized")
	assertContains(t, typesContent, "InUse types.List")
	assertContains(t, typesContent, "InUse []types.String")
	assertContains(t, typesContent, "func (m CertificateModel) MarshalJSON()")
	assertContains(t, typesContent, "func CertificateTerraformNameToAPIName(name string) string")
	assertContains(t, typesContent, "apiKey := CertificateTerraformNameToAPIName(key)")
	assertContains(t, typesContent, "output[apiKey] = value")
	assertContains(t, typesContent, "func CertificateAPIValueToTerraformValue(value any, typ attr.Type) (attr.Value, error)")
	assertContains(t, typesContent, "types.ListValueFrom(context.Background(), types.StringType, input.InUse)")

	dataSourceContent := renderTemplate(t, "data_source", certificate)
	assertContains(t, dataSourceContent, "applyCertificateAPIToState(apiModel, &model, false, false)")

	docContent := renderTemplate(t, "doc", certificate)
	assertContains(t, docContent, `resource "criblio_certificate" "my_certificate"`)
	assertContains(t, docContent, `display_name = "Upstream Certificate"`)
	assertContains(t, docContent, `group_id = "default"`)
	assertContains(t, docContent, `name = "precision"`)

	destination := resourceByName(t, resources, "destination")
	destinationTypes := renderTemplate(t, "types", destination)
	assertContains(t, destinationTypes, "OutputAzureBlob *OutputAzureBlobModel")
	assertContains(t, destinationTypes, "OutputElastic *OutputElasticModel")
	assertContains(t, destinationTypes, "OutputS3 *OutputS3Model")
	discriminatorTypes := renderTemplate(t, "types", parser.ResourceDef{
		StructName: "Destination",
		OneOfVariants: []parser.OneOfVariantDef{{
			GoName:             "OutputChronicle",
			ModelName:          "OutputChronicleModel",
			TerraformName:      "output_chronicle",
			DiscriminatorField: "type",
			DiscriminatorValue: "chronicle",
			Fields: []parser.FieldDef{{
				APIName:       "type",
				TerraformName: "type",
				GoName:        "Type",
				Type:          "string",
				Enum:          []string{"chronicle"},
			}},
		}},
	})
	assertContains(t, discriminatorTypes, `if _, ok := output["type"]; !ok {`)
	assertContains(t, discriminatorTypes, `output["type"] = "chronicle"`)
	discriminatorResource := renderTemplate(t, "resource", parser.ResourceDef{
		StructName: "Destination",
		OneOfVariants: []parser.OneOfVariantDef{{
			TerraformName: "output_chronicle",
			Fields: []parser.FieldDef{{
				APIName:       "type",
				TerraformName: "type",
				Type:          "string",
				Optional:      true,
				Computed:      true,
				Enum:          []string{"chronicle"},
				ValidateEnum:  true,
			}},
		}},
	})
	assertContains(t, discriminatorResource, `stringvalidator.OneOf("chronicle")`)

	nestedOneOfTypes := renderTemplate(t, "types", parser.ResourceDef{
		StructName: "Monitor",
		OneOfVariants: []parser.OneOfVariantDef{{
			GoName:                "AnomalyConfig",
			ModelName:             "AnomalyConfigModel",
			TerraformName:         "anomaly_config",
			NestUnder:             "detectionConfig",
			ParentRequired:        true,
			RequestField:          true,
			UpdateField:           true,
			DiscriminatorAtParent: true,
			DiscriminatorField:    "type",
			DiscriminatorValue:    "anomaly",
			Fields: []parser.FieldDef{{
				APIName:       "algorithm",
				TerraformName: "algorithm",
				GoName:        "Algorithm",
				Type:          "string",
				RequestField:  true,
			}},
		}},
	})
	assertContains(t, nestedOneOfTypes, `output["detectionConfig"] = value`)
	assertNotContains(t, nestedOneOfTypes, `for key, item := range value`)
	assertContains(t, nestedOneOfTypes, `multiple oneOf variants configured for detectionConfig`)
	assertContains(t, nestedOneOfTypes, `exactly one oneOf variant must be configured for detectionConfig`)
	assertContains(t, nestedOneOfTypes, `if value, ok := raw["type"].(string); ok`)
	assertContains(t, nestedOneOfTypes, `nested, ok := raw["detectionConfig"].(map[string]any)`)
	assertContains(t, nestedOneOfTypes, `m.AnomalyConfig.unmarshalPayload(nested)`)

	computedNestedResource := renderTemplate(t, "resource", parser.ResourceDef{
		StructName: "Monitor",
		OneOfVariants: []parser.OneOfVariantDef{{
			TerraformName:  "api_only_config",
			ParentComputed: true,
		}},
	})
	assertContains(t, computedNestedResource, `"api_only_config": schema.SingleNestedAttribute{`)
	assertContains(t, computedNestedResource, "Computed: true,")

	destinationResource := renderTemplate(t, "resource", destination)
	assertContains(t, destinationResource, "if api.OutputAzureBlob != nil")
	assertContains(t, destinationResource, "state.OutputAzureBlob = &OutputAzureBlobModel{}")
	assertContains(t, destinationResource, "stringFromAPIOrPrior(api.OutputAzureBlob.AccountKey.ValueString(), state.OutputAzureBlob.AccountKey)")
	destinationListDataSource := renderTemplate(t, "list_data_source", destination)
	assertContains(t, destinationListDataSource, `"id": schema.StringAttribute{`)
	assertContains(t, destinationListDataSource, `"output_azure_blob": schema.SingleNestedAttribute{`)
	assertContains(t, destinationListDataSource, `"id": item.ID,`)

	searchSource := parser.ResourceDef{
		StructName: "SearchSource",
		Fields: []parser.FieldDef{{
			APIName: "authTokens", TerraformName: "auth_tokens", GoName: "AuthTokens",
			Type: "array", ElementType: "object", RequestField: true, Optional: true, Computed: true, UseStateForUnknown: true,
		}},
	}
	searchSourceTypes := renderTemplate(t, "types", searchSource)
	assertContains(t, searchSourceTypes, "searchSourceAuthTokensToAPI(output)")
	assertContains(t, searchSourceTypes, "searchSourceAuthTokensFromAPI(raw)")
	assertContains(t, renderTemplate(t, "resource", searchSource), "mergeSearchSourceAuthTokenState(api.AuthTokens, state.AuthTokens, api.Type.ValueString())")
	assertContains(t, renderTemplate(t, "resource", searchSource), "listplanmodifier.UseStateForUnknown()")
	assertContains(t, renderTemplate(t, "resource", searchSource), "r.api.updateWithPreservedAuth(ctx, requestModel)")

	source := parser.ResourceDef{
		StructName: "Source",
		OneOfVariants: []parser.OneOfVariantDef{
			{
				TerraformName: "input_collection",
				ModelName:     "InputCollectionModel",
				Fields:        []parser.FieldDef{{TerraformName: "id", GoName: "ID", Type: "string"}},
			},
		},
	}
	sourceTypes := renderTemplate(t, "types", source)
	assertContains(t, sourceTypes, "Items types.List")
	assertContains(t, sourceTypes, "func SourceLegacyItemsAttrTypes() map[string]attr.Type")
	assertContains(t, sourceTypes, "normalizeHTTPRawExtendedAuthTokens(raw)")
	packSource := source
	packSource.StructName = "PackSource"
	assertContains(t, renderTemplate(t, "types", packSource), "normalizeHTTPRawExtendedAuthTokens(raw)")
	sourceResource := renderTemplate(t, "resource", source)
	assertContains(t, sourceResource, "normalizeHTTPRawExtendedAuthTokenState(model.InputHttpRaw.AuthTokensExt)")
	assertContains(t, renderTemplate(t, "resource", packSource), "normalizeHTTPRawExtendedAuthTokenState(model.InputHttpRaw.AuthTokensExt)")
	assertContains(t, sourceResource, `"items": schema.ListNestedAttribute{`)
	assertContains(t, sourceResource, `"input_collection": schema.SingleNestedAttribute{`)

	collector := parser.ResourceDef{
		StructName: "Collector",
		OneOfVariants: []parser.OneOfVariantDef{
			{
				GoName:             "InputCollectorAzureBlob",
				TerraformName:      "input_collector_azure_blob",
				ModelName:          "InputCollectorAzureBlobModel",
				DiscriminatorValue: "azureblob",
				Fields: []parser.FieldDef{
					{APIName: "id", TerraformName: "id", GoName: "ID", Type: "string"},
				},
			},
			{
				GoName:             "InputCollectorGCS",
				TerraformName:      "input_collector_gcs",
				ModelName:          "InputCollectorGCSModel",
				DiscriminatorValue: "gcs",
				Fields: []parser.FieldDef{
					{APIName: "id", TerraformName: "id", GoName: "ID", Type: "string"},
				},
			},
			{
				GoName:             "InputCollectorHealthCheck",
				TerraformName:      "input_collector_health_check",
				ModelName:          "InputCollectorHealthCheckModel",
				DiscriminatorValue: "healthcheck",
				Fields: []parser.FieldDef{
					{APIName: "id", TerraformName: "id", GoName: "ID", Type: "string"},
				},
			},
		},
	}
	collectorTypes := renderTemplate(t, "types", collector)
	assertContains(t, collectorTypes, `case "azureblob", "azure_blob":`)
	assertContains(t, collectorTypes, `case "gcs", "google_cloud_storage":`)
	assertContains(t, collectorTypes, `case "healthcheck", "health_check":`)
	assertContains(t, collectorTypes, `decodeCollectorSavedState(data, raw)`)
	for _, name := range []string{"Collector", "PackCollector"} {
		assertContains(t, renderTemplate(t, "doc", parser.ResourceDef{StructName: name}), "attribute accepts both legacy string maps and nested objects")
	}

	searchDatasetResource := renderTemplate(t, "resource", parser.ResourceDef{
		StructName: "SearchDataset",
		OneOfVariants: []parser.OneOfVariantDef{
			{GoName: "DatasetS3", TerraformName: "s3_dataset", Fields: []parser.FieldDef{{TerraformName: "id", GoName: "ID", Type: "string"}}},
			{GoName: "DatasetCriblSearch", TerraformName: "cribl_search_dataset", Fields: []parser.FieldDef{{TerraformName: "id", GoName: "ID", Type: "string"}}},
		},
	})
	assertContains(t, searchDatasetResource, "var _ resource.ResourceWithModifyPlan = &SearchDatasetResource{}")
	assertContains(t, searchDatasetResource, "func (r *SearchDatasetResource) ModifyPlan(")
	assertContains(t, searchDatasetResource, `"s3_dataset",`)
	assertContains(t, searchDatasetResource, `"cribl_search_dataset",`)
	assertContains(t, searchDatasetResource, `req.Config.GetAttribute(ctx, root.AtName("id"), &id)`)
	assertContains(t, searchDatasetResource, `resp.Plan.SetAttribute(ctx, path.Root("id"), id)`)
	assertContains(t, searchDatasetResource, `resp.RequiresReplace = append(resp.RequiresReplace, root.AtName("id"))`)
	searchDatasetDoc := renderTemplate(t, "doc", parser.ResourceDef{StructName: "SearchDataset"})
	assertContains(t, searchDatasetDoc, "The computed top-level `id` is available during planning")
	assertContains(t, searchDatasetDoc, "Changing the configured ID replaces the Dataset.")

	searchDatasetTypes := renderTemplate(t, "types", parser.ResourceDef{
		StructName: "SearchDataset",
		OneOfVariants: []parser.OneOfVariantDef{
			{GoName: "DatasetCriblSearch", ModelName: "DatasetCriblSearchModel", DiscriminatorValue: "cribl_search"},
		},
	})
	assertContains(t, searchDatasetTypes, `if provider, ok := input["provider"].(string); ok && provider == "lakehouse" {`)
	assertContains(t, searchDatasetTypes, `return "cribl_search"`)

	searchDatasetProvider := parser.ResourceDef{
		StructName: "SearchDatasetProvider",
		Read: parser.OperationDef{
			Path:       "/m/{groupId}/search/dataset-providers/{id}",
			PathParams: []parser.FieldDef{{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID"}, {APIName: "id", TerraformName: "id", GoName: "ID"}},
		},
		Update: parser.OperationDef{
			Path:       "/m/{groupId}/search/dataset-providers/{id}",
			PathParams: []parser.FieldDef{{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID"}, {APIName: "id", TerraformName: "id", GoName: "ID"}},
		},
		Delete: parser.OperationDef{
			Path:       "/m/{groupId}/search/dataset-providers/{id}",
			PathParams: []parser.FieldDef{{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID"}, {APIName: "id", TerraformName: "id", GoName: "ID"}},
		},
		OneOfVariants: []parser.OneOfVariantDef{
			{GoName: "S3Provider", Fields: []parser.FieldDef{{TerraformName: "id", GoName: "ID"}}},
		},
	}
	searchDatasetProviderClient := renderTemplate(t, "client", searchDatasetProvider)
	assertContains(t, searchDatasetProviderClient, "func searchDatasetProviderID(model SearchDatasetProviderModel) string")
	assertContains(t, searchDatasetProviderClient, "searchDatasetProviderID(model)")

	notificationTargetTest := renderTemplate(t, "test", parser.ResourceDef{StructName: "NotificationTarget"})
	assertContains(t, notificationTargetTest, "func TestNotificationTarget(t *testing.T)")
	assertContains(t, notificationTargetTest, "notificationTargetConfig(id, \"created\")")
	assertContains(t, notificationTargetTest, "ImportStateVerifyIgnore: notificationTargetImportStateVerifyIgnore()")
	assertContains(t, notificationTargetTest, `"sns_target.system_fields",`)
	assertNotContains(t, notificationTargetTest, "Generated acceptance scaffold")

	appTest := renderTemplate(t, "test", parser.ResourceDef{StructName: "App"})
	assertContains(t, appTest, "func TestApp(t *testing.T)")
	assertContains(t, appTest, `os.ReadFile("../../examples/apps/main.tf")`)
	assertContains(t, appTest, `t.Skip("Apps API is not supported on-prem")`)
	assertNotContains(t, appTest, `time.Sleep`)
	assertNotContains(t, appTest, `appOnPremConfig`)
	assertContains(t, appTest, `acctest.RandStringFromCharSet`)
	assertContains(t, appTest, `"criblio_app.create_app"`)
	assertContains(t, appTest, `"criblio_app.import_from_file"`)
	assertContains(t, appTest, `"criblio_app.import_from_url"`)
	assertContains(t, appTest, `"criblio_app.import_from_git"`)
	assertContains(t, appTest, "PlanOnly:")
	assertNotContains(t, appTest, "CRIBL_TEST_APP_SOURCE")
	assertNotContains(t, appTest, "Generated acceptance scaffold")

	appResource := renderTemplate(t, "resource", parser.ResourceDef{
		StructName: "App",
		Fields: []parser.FieldDef{{
			TerraformName:      "author",
			GoName:             "Author",
			Type:               "string",
			Optional:           true,
			Computed:           true,
			ForceNew:           true,
			StrictForceNew:     true,
			UseStateForUnknown: true,
		}},
	})
	assertContains(t, appResource, "stringplanmodifier.RequiresReplace()")
	assertContains(t, appResource, "stringplanmodifier.UseStateForUnknown()")

	searchDatasetProviderTest := renderTemplate(t, "test", parser.ResourceDef{StructName: "SearchDatasetProvider"})
	assertContains(t, searchDatasetProviderTest, "func TestSearchDatasetProvider(t *testing.T)")
	assertContains(t, searchDatasetProviderTest, "searchDatasetProviderConfig(apiHTTPID, elasticID, s3ID, \"created\")")
	assertContains(t, searchDatasetProviderTest, "api_elasticsearch")
	assertContains(t, searchDatasetProviderTest, `ImportStateVerifyIgnore: []string{
						"description",
						"apihttp.description",`)
	assertNotContains(t, searchDatasetProviderTest, "Generated acceptance scaffold")

	searchDatasetProviderTest = renderTemplate(t, "test", parser.ResourceDef{
		StructName:   "SearchDatasetProvider",
		TypeName:     "criblio_search_dataset_provider",
		ListTypeName: "criblio_search_dataset_providers",
		Create: parser.OperationDef{
			Path: "/m/{groupId}/search/dataset-providers",
		},
		Read: parser.OperationDef{
			Path: "/m/{groupId}/search/dataset-providers/{id}",
			PathParams: []parser.FieldDef{
				{TerraformName: "group_id", GoName: "GroupID", PathParam: true},
				{TerraformName: "id", GoName: "ID", PathParam: true},
			},
		},
		List: parser.OperationDef{
			Path:       "/m/{groupId}/search/dataset-providers",
			PathParams: []parser.FieldDef{{TerraformName: "group_id", GoName: "GroupID", PathParam: true}},
		},
		Fields: []parser.FieldDef{
			{TerraformName: "group_id", GoName: "GroupID", PathParam: true},
			{TerraformName: "id", GoName: "ID", PathParam: true},
		},
	})
	assertContains(t, searchDatasetProviderTest, `data "criblio_search_dataset_provider" "api_http"`)
	assertContains(t, searchDatasetProviderTest, `data "criblio_search_dataset_providers" "all"`)
	assertContains(t, searchDatasetProviderTest, `resource.TestCheckResourceAttrPair("data.criblio_search_dataset_provider.api_http", "id", "criblio_search_dataset_provider.my_searchdatasetprovider", "id")`)
	assertContains(t, searchDatasetProviderTest, `testCheckListDataSourceHasItems("data.criblio_search_dataset_providers.all")`)
	assertNotContains(t, searchDatasetProviderTest, `group_id = "default_search"`)

	mappingRuleset := resourceByName(t, resources, "mapping_ruleset")
	mappingRulesetResource := renderTemplate(t, "resource", mappingRuleset)
	assertContains(t, mappingRulesetResource, `"conf": schema.SingleNestedAttribute{`)
	assertContains(t, mappingRulesetResource, `"add": schema.ListNestedAttribute{`)
	assertContains(t, mappingRulesetResource, `"name": schema.StringAttribute{`)
	assertContains(t, mappingRulesetResource, `"value": schema.StringAttribute{`)
	assertContains(t, mappingRulesetResource, `"id": schema.StringAttribute{`)
	assertContains(t, mappingRulesetResource, "Optional: true,")

	mappingRulesetDataSource := renderTemplate(t, "data_source", mappingRuleset)
	assertContains(t, mappingRulesetDataSource, `"conf": schema.SingleNestedAttribute{`)
	assertContains(t, mappingRulesetDataSource, `"labels": schema.ListAttribute{`)
	assertContains(t, mappingRulesetDataSource, "ElementType: types.StringType,")
	assertContains(t, mappingRulesetDataSource, `"add": schema.ListNestedAttribute{`)
	assertContains(t, mappingRulesetDataSource, `"name": schema.StringAttribute{`)
	assertContains(t, mappingRulesetDataSource, `"value": schema.StringAttribute{`)

	mappingRulesetTypes := renderTemplate(t, "types", mappingRuleset)
	assertContains(t, mappingRulesetTypes, "func mappingRulesetID(model MappingRulesetModel) string")
	assertContains(t, mappingRulesetTypes, `return "default"`)
	assertContains(t, mappingRulesetTypes, `function["id"] = "eval"`)
	assertContains(t, mappingRulesetTypes, `function["final"] = true`)
	assertContains(t, mappingRulesetTypes, `add["name"] = "groupId"`)
	mappingRulesetDoc := renderTemplate(t, "doc", mappingRuleset)
	assertContains(t, mappingRulesetDoc, "- `final` (Boolean)")
	assertContains(t, mappingRulesetDoc, "- `name` (String)")

	key := resourceByName(t, resources, "Key")
	keyClient := renderTemplate(t, "client", key)
	assertContains(t, keyClient, `"net/url"`)
	assertContains(t, keyClient, `id := model.ID.ValueString()`)
	assertContains(t, keyClient, `fmt.Sprintf("/m/%s/system/keys?id=%s", model.GroupID.ValueString(), url.QueryEscape(id))`)
	assertContains(t, keyClient, `return normalizeKeyAPIModel(apiModel, id), err`)
	assertContains(t, keyClient, `restclient.Get[[]KeyModel](ctx, a.client, fmt.Sprintf("/m/%s/system/keys", model.GroupID.ValueString()))`)
	assertContains(t, keyClient, `id := keyAPIID(model)`)
	assertContains(t, keyClient, `if item.ID.ValueString() == id`)
	assertContains(t, keyClient, `model.ID = types.StringValue(apiID)`)
	assertContains(t, keyClient, `The keys API does not support deleting key metadata`)
	assertContains(t, keyClient, `func keyAPIID(model KeyModel) string`)
	assertContains(t, keyClient, `func normalizeKeyAPIModel(model *KeyModel, terraformID string) *KeyModel`)
	keyResource := renderTemplate(t, "resource", key)
	assertContains(t, keyResource, `"algorithm": schema.StringAttribute{`)
	assertContains(t, keyResource, "Optional: true,")
	assertContains(t, keyResource, "Computed: true,")
	assertContains(t, keyResource, "state.Algorithm = types.StringNull()")
	keyTypes := renderTemplate(t, "types", key)
	assertContains(t, keyTypes, `output["algorithm"] = value`)

	jsonString := parser.ResourceDef{
		StructName: "Schema",
		Fields: []parser.FieldDef{
			{
				APIName:       "schema",
				TerraformName: "schema",
				GoName:        "Schema",
				Type:          "string",
				CustomType:    "jsontypes.NormalizedType{}",
				RequestField:  true,
			},
		},
	}
	jsonStringTypes := renderTemplate(t, "types", jsonString)
	assertContains(t, jsonStringTypes, `value := m.Schema.ValueString()`)
	assertContains(t, jsonStringTypes, `output["schema"] = value`)
	assertNotContains(t, jsonStringTypes, `convert schema to API value`)

	noRead := parser.ResourceDef{
		StructName: "LakehouseDatasetConnection",
		NoRead:     true,
		Create: parser.OperationDef{
			Method: "POST",
			Path:   "/products/lake/lakes/default/lakehouses/{lakehouse_id}/datasets/{lake_dataset_id}/connections",
			PathParams: []parser.FieldDef{
				{APIName: "lakehouse_id", GoName: "LakehouseID"},
				{APIName: "lake_dataset_id", GoName: "LakeDatasetID"},
			},
		},
		Update: parser.OperationDef{
			Method: "PATCH",
			Path:   "/products/lake/lakes/default/lakehouses/{lakehouse_id}/datasets/{lake_dataset_id}/connections",
			PathParams: []parser.FieldDef{
				{APIName: "lakehouse_id", GoName: "LakehouseID"},
				{APIName: "lake_dataset_id", GoName: "LakeDatasetID"},
			},
		},
	}
	noReadClient := renderTemplate(t, "client", noRead)
	assertContains(t, noReadClient, "restclient.PostNoResponse(ctx, a.client")
	assertContains(t, noReadClient, "restclient.PatchNoResponse(ctx, a.client")
	assertNotContains(t, noReadClient, "response envelope")

	actionResponse := parser.ResourceDef{
		StructName:     "Commit",
		Action:         true,
		ActionResponse: true,
		Create: parser.OperationDef{
			Method: "POST",
			Path:   "/version/commit",
		},
	}
	actionResponseClient := renderTemplate(t, "client", actionResponse)
	assertContains(t, actionResponseClient, "return restclient.PostFullResponse[CommitModel, CommitModel]")

	legacyList := parser.ResourceDef{
		StructName: "Commit",
		Fields: []parser.FieldDef{{
			TerraformName:   "items",
			GoName:          "Items",
			Type:            "array",
			ElementType:     "object",
			NestedAttrTypes: "CommitItemsAttrTypes",
			Computed:        true,
			ListAttribute:   true,
			Fields:          []parser.FieldDef{{TerraformName: "commit", Type: "string", Computed: true}},
		}},
	}
	legacyListResource := renderTemplate(t, "resource", legacyList)
	assertContains(t, legacyListResource, `"items": schema.ListAttribute{`)
	assertContains(t, legacyListResource, `ElementType: types.ObjectType{AttrTypes: CommitItemsAttrTypes()}`)

	mappingRulesetResource = renderTemplate(t, "resource", mappingRuleset)
	assertContains(t, mappingRulesetResource, `state.Conf = types.ObjectNull(MappingRulesetConfAttrTypes())`)

	fixedIdentity := parser.ResourceDef{
		StructName: "Routes",
		TypeName:   "criblio_routes",
		Create: parser.OperationDef{
			Method: "PATCH",
			Path:   "/m/{groupId}/routes/{id}",
		},
		Read: parser.OperationDef{
			Method: "GET",
			Path:   "/m/{groupId}/routes/{id}",
		},
		Update: parser.OperationDef{
			Method: "PATCH",
			Path:   "/m/{groupId}/routes/{id}",
		},
		Delete: parser.OperationDef{
			Method: "PATCH",
			Path:   "/m/{groupId}/routes/{id}",
			ResetBody: map[string]any{
				"id": "default",
				"routes": []any{
					map[string]any{
						"name":     "Default",
						"filter":   "true",
						"pipeline": "main",
						"final":    true,
						"disabled": false,
					},
				},
			},
		},
		Fields: []parser.FieldDef{
			{
				APIName:       "id",
				TerraformName: "id",
				GoName:        "ID",
				Type:          "string",
				Optional:      true,
				Computed:      true,
				ForceNew:      true,
				PathParam:     true,
				FixedValue:    "default",
			},
		},
	}
	fixedResource := renderTemplate(t, "resource", fixedIdentity)
	assertContains(t, fixedResource, `"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"`)
	assertContains(t, fixedResource, `"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"`)
	assertContains(t, fixedResource, `Default: stringdefault.StaticString("default")`)
	assertContains(t, fixedResource, `stringvalidator.OneOf("default")`)
	assertContains(t, fixedResource, `state.ID = types.StringValue("default")`)
	fixedClient := renderTemplate(t, "client", fixedIdentity)
	assertContains(t, fixedClient, `body := map[string]any{"id": "default", "routes": []any{map[string]any{"disabled": false, "filter": "true", "final": true, "name": "Default", "pipeline": "main"}}}`)
	assertContains(t, fixedClient, `restclient.Patch[map[string]any, RoutesModel]`)
	fixedDataSource := renderTemplate(t, "data_source", fixedIdentity)
	assertContains(t, fixedDataSource, `Optional: true`)
	assertContains(t, fixedDataSource, `Computed: true`)
	assertContains(t, fixedDataSource, `model.ID = types.StringValue("default")`)
	assertNotContains(t, fixedDataSource, `Required: true`)

	defaultIdentity := fixedIdentity
	defaultIdentity.StructName = "DatasetRuleset"
	defaultIdentity.TypeName = "criblio_search_dataset_ruleset"
	defaultIdentity.Fields = []parser.FieldDef{
		{
			APIName:       "id",
			TerraformName: "id",
			GoName:        "ID",
			Type:          "string",
			Optional:      true,
			Computed:      true,
			ForceNew:      true,
			PathParam:     true,
			DefaultValue:  "default",
			Enum:          []string{"default", "metrics"},
			ValidateEnum:  true,
		},
	}
	defaultResource := renderTemplate(t, "resource", defaultIdentity)
	assertContains(t, defaultResource, `Default: stringdefault.StaticString("default")`)
	assertContains(t, defaultResource, `stringvalidator.OneOf("default", "metrics")`)
	assertNotContains(t, defaultResource, `state.ID = types.StringValue("default")`)
	defaultDataSource := renderTemplate(t, "data_source", defaultIdentity)
	assertContains(t, defaultDataSource, `model.ID = types.StringValue("default")`)

	packPipeline := parser.ResourceDef{
		StructName: "PackPipeline",
		TypeName:   "criblio_pack_pipeline",
		Create: parser.OperationDef{
			Method: "POST",
			Path:   "/m/{groupId}/p/{pack}/pipelines",
			PathParams: []parser.FieldDef{
				{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID"},
				{APIName: "pack", TerraformName: "pack", GoName: "Pack"},
			},
		},
		Read: parser.OperationDef{
			Method: "GET",
			Path:   "/m/{groupId}/p/{pack}/pipelines/{id}",
			PathParams: []parser.FieldDef{
				{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID"},
				{APIName: "pack", TerraformName: "pack", GoName: "Pack"},
				{APIName: "id", TerraformName: "id", GoName: "ID"},
			},
		},
		Update: parser.OperationDef{
			Method:         "PATCH",
			Path:           "/m/{groupId}/p/{pack}/pipelines/{id}",
			ReadAfterWrite: true,
			PathParams: []parser.FieldDef{
				{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID"},
				{APIName: "pack", TerraformName: "pack", GoName: "Pack"},
				{APIName: "id", TerraformName: "id", GoName: "ID"},
			},
		},
	}
	packPipelineClient := renderTemplate(t, "client", packPipeline)
	assertContains(t, packPipelineClient, `"errors"`)
	assertContains(t, packPipelineClient, `if packPipelineAlreadyExists(err) {`)
	assertContains(t, packPipelineClient, `return a.Update(ctx, model)`)
	assertContains(t, packPipelineClient, `func packPipelineAlreadyExists(err error) bool`)

	packLookups := parser.ResourceDef{
		StructName: "PackLookups",
		TypeName:   "criblio_pack_lookups",
		Fields: []parser.FieldDef{
			{APIName: "content", TerraformName: "content", GoName: "Content", Type: "string", Optional: true},
		},
		Create: parser.OperationDef{
			Method: "POST",
			Path:   "/m/{groupId}/p/{pack}/system/lookups",
			PathParams: []parser.FieldDef{
				{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID"},
				{APIName: "pack", TerraformName: "pack", GoName: "Pack"},
			},
		},
		Read: parser.OperationDef{
			Method: "GET",
			Path:   "/m/{groupId}/p/{pack}/system/lookups/{id}",
			PathParams: []parser.FieldDef{
				{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID"},
				{APIName: "pack", TerraformName: "pack", GoName: "Pack"},
				{APIName: "id", TerraformName: "id", GoName: "ID"},
			},
		},
		Update: parser.OperationDef{
			Method: "PATCH",
			Path:   "/m/{groupId}/p/{pack}/system/lookups/{id}",
			PathParams: []parser.FieldDef{
				{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID"},
				{APIName: "pack", TerraformName: "pack", GoName: "Pack"},
				{APIName: "id", TerraformName: "id", GoName: "ID"},
			},
		},
		Delete: parser.OperationDef{
			Method: "DELETE",
			Path:   "/m/{groupId}/p/{pack}/system/lookups/{id}",
			PathParams: []parser.FieldDef{
				{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID"},
				{APIName: "pack", TerraformName: "pack", GoName: "Pack"},
				{APIName: "id", TerraformName: "id", GoName: "ID"},
			},
		},
	}
	packLookupsClient := renderTemplate(t, "client", packLookups)
	assertContains(t, packLookupsClient, `"net/url"`)
	assertContains(t, packLookupsClient, `if err := uploadPackLookupFileContent(ctx, a.client, model, id); err != nil`)
	assertContains(t, packLookupsClient, `for _, id := range lookupFileAPIIDs(configuredID)`)
	assertContains(t, packLookupsClient, `downloadPackLookupFileContent(ctx, a.client, model.GroupID.ValueString(), packID, id)`)
	assertContains(t, packLookupsClient, `return normalizePackLookupsAPIModel(apiModel, configuredID), nil`)
	assertContains(t, packLookupsClient, `func uploadPackLookupFileContent(ctx context.Context, client *restclient.Client, model PackLookupsModel, id string) error`)
	assertContains(t, packLookupsClient, `func downloadPackLookupFileContent(ctx context.Context, client *restclient.Client, groupID, packID, id string) (*string, error)`)
	assertContains(t, packLookupsClient, `url.QueryEscape(filename)`)
	packLookupsResource := renderTemplate(t, "resource", packLookups)
	assertContains(t, packLookupsResource, `if !api.Content.IsNull() && !api.Content.IsUnknown() {`)
	assertContains(t, packLookupsResource, `state.Content = api.Content`)
	assertNotContains(t, packLookupsResource, `state.Content.IsNull() || state.Content.IsUnknown()`)

	fixedAPIField := parser.ResourceDef{
		Name:     "searchengine",
		FileStem: "search_engine",
		TypeName: "criblio_search_engine",
		Fields: []parser.FieldDef{
			{
				APIName:       "engineType",
				TerraformName: "engine_type",
				Type:          "string",
				Optional:      true,
				Computed:      true,
				FixedValue:    "local",
			},
			{APIName: "id", TerraformName: "id", Type: "string", Required: true},
			{APIName: "tierSize", TerraformName: "tier_size", Type: "string", Required: true},
		},
		Create: parser.OperationDef{
			Examples: []parser.ExampleDef{
				{
					Name: "minimal",
					Value: map[string]any{
						"engineType": "local",
						"id":         "engine-01",
						"tierSize":   "small",
					},
				},
			},
		},
	}
	assertNotContains(t, docSchema(fixedAPIField), "engine_type")
	fixedAPIFieldExample, ok := upstreamExampleUsage(fixedAPIField)
	if !ok {
		t.Fatalf("upstreamExampleUsage returned no example")
	}
	assertNotContains(t, fixedAPIFieldExample, "engine_type")
	assertContains(t, fixedAPIFieldExample, `id = "engine-01"`)
}

func TestOneOfPreferStatePreservesConfiguredValue(t *testing.T) {
	resource := parser.ResourceDef{
		StructName: "Destination",
		OneOfVariants: []parser.OneOfVariantDef{{
			GoName:    "OutputRouter",
			ModelName: "OutputRouterModel",
			Fields: []parser.FieldDef{{
				GoName:        "Rules",
				ApplyStrategy: "preferState",
			}},
		}},
	}

	content := renderTemplate(t, "resource", resource)
	assertContains(t, content, "if !preserveInputs || state.OutputRouter.Rules.IsUnknown() || (fillMissingInputs && state.OutputRouter.Rules.IsNull())")
	assertContains(t, content, "} else if state.OutputRouter.Rules.IsUnknown() {")
}

func TestDocSchemaDeduplicatesNestedSectionsAndPreservesAnchors(t *testing.T) {
	sharedFields := []parser.FieldDef{{
		TerraformName: "enabled",
		Type:          "boolean",
		Required:      true,
		Description:   "Resume processing after an interruption.",
	}}
	resource := parser.ResourceDef{OneOfVariants: []parser.OneOfVariantDef{
		{
			TerraformName: "input_one",
			Fields: []parser.FieldDef{{
				TerraformName: "checkpointing",
				Type:          "object",
				Optional:      true,
				Fields:        sharedFields,
			}},
		},
		{
			TerraformName: "input_two",
			Fields: []parser.FieldDef{{
				TerraformName: "checkpointing",
				Type:          "object",
				Optional:      true,
				Fields:        sharedFields,
			}},
		},
	}}

	doc := docSchema(resource)
	assertContains(t, doc, `<a id="nestedatt--input_one--checkpointing"></a>`)
	assertContains(t, doc, `<a id="nestedatt--input_two--checkpointing"></a>`)
	if got := strings.Count(doc, "- `enabled` (Boolean)"); got != 1 {
		t.Fatalf("nested schema body rendered %d times, want 1", got)
	}
	if got := strings.Count(doc, "Resume processing after an interruption."); got != 1 {
		t.Fatalf("deduplicated schema description rendered %d times, want 1", got)
	}
}

func TestDocSchemaPreservesRepeatedDescriptionsInSmallDocuments(t *testing.T) {
	resource := parser.ResourceDef{Fields: []parser.FieldDef{
		{TerraformName: "first", Type: "string", Optional: true, Description: "Shared description."},
		{TerraformName: "second", Type: "string", Optional: true, Description: "Shared description."},
	}}

	if got := strings.Count(docSchema(resource), "Shared description."); got != 2 {
		t.Fatalf("shared description rendered %d times, want 2", got)
	}
}

func TestRendererRejectsOversizedRegistryDocument(t *testing.T) {
	resource := parser.ResourceDef{
		Name:     "oversized",
		FileStem: "oversized",
		TypeName: "criblio_oversized",
		Fields: []parser.FieldDef{{
			TerraformName: "value",
			Type:          "string",
			Optional:      true,
			Description:   strings.Repeat("x", terraformRegistryDocMaxBytes),
		}},
		Create: parser.OperationDef{Path: "/oversized"},
	}

	_, err := newRenderer(t.TempDir(), nil).render([]parser.ResourceDef{resource})
	if err == nil || !strings.Contains(err.Error(), "Terraform Registry truncates documents") {
		t.Fatalf("render error = %v, want Terraform Registry size error", err)
	}
}

func TestUpstreamExampleUsagePrefersRichestExample(t *testing.T) {
	resource := parser.ResourceDef{
		Name:     "searchmacro",
		FileStem: "search_macro",
		TypeName: "criblio_search_macro",
		Create: parser.OperationDef{
			Examples: []parser.ExampleDef{
				{
					Name: "minimal",
					Value: map[string]any{
						"id":          "all_events",
						"replacement": "true",
					},
				},
				{
					Name: "full",
					Value: map[string]any{
						"id":          "error_filter",
						"description": "Filters to high-severity events.",
						"replacement": `severity >= "Error"`,
						"tags":        "errors,prod",
					},
				},
			},
		},
		Fields: []parser.FieldDef{
			{APIName: "description", TerraformName: "description", Type: "string", Optional: true},
			{APIName: "groupId", TerraformName: "group_id", Type: "string", Required: true, PathParam: true},
			{APIName: "id", TerraformName: "id", Type: "string", Required: true},
			{APIName: "replacement", TerraformName: "replacement", Type: "string", Required: true},
			{APIName: "tags", TerraformName: "tags", Type: "string", Optional: true},
		},
	}

	got, ok := upstreamExampleUsage(resource)
	if !ok {
		t.Fatalf("upstreamExampleUsage returned no example")
	}
	assertContains(t, got, `id = "error_filter"`)
	assertContains(t, got, `description = "Filters to high-severity events."`)
	assertContains(t, got, `replacement = "severity >= \"Error\""`)
	assertContains(t, got, `tags = "errors,prod"`)
	assertContains(t, got, `group_id = "default_search"`)
	assertNotContains(t, got, `id = "all_events"`)
}

func TestUpstreamExampleUsageEscapesTerraformInterpolation(t *testing.T) {
	resource := parser.ResourceDef{
		Name:     "destination",
		FileStem: "destination",
		TypeName: "criblio_destination",
		Create: parser.OperationDef{
			Examples: []parser.ExampleDef{
				{
					Name: "s3",
					Value: map[string]any{
						"id":       "out-s3-main",
						"destPath": "`logs/${C.Time.strftime(_time, '%Y/%m/%d')}`",
					},
				},
			},
		},
		Fields: []parser.FieldDef{
			{APIName: "groupId", TerraformName: "group_id", Type: "string", Required: true, PathParam: true},
			{APIName: "id", TerraformName: "id", Type: "string", Required: true},
			{APIName: "destPath", TerraformName: "dest_path", Type: "string", Optional: true},
		},
	}

	got, ok := upstreamExampleUsage(resource)
	if !ok {
		t.Fatalf("upstreamExampleUsage returned no example")
	}
	assertContains(t, got, "dest_path = \"`logs/$${C.Time.strftime(_time, '%Y/%m/%d')}`\"")
	assertNotContains(t, got, "dest_path = \"`logs/${C.Time.strftime")
}

func TestPathExprOrdersParamsByPathTemplate(t *testing.T) {
	resource := parser.ResourceDef{
		StructName: "PackBreakers",
		TypeName:   "criblio_pack_breakers",
	}
	op := parser.OperationDef{
		Path: "/m/{groupId}/p/{pack}/lib/breakers/{id}",
		PathParams: []parser.FieldDef{
			{APIName: "pack", TerraformName: "pack", GoName: "Pack"},
			{APIName: "id", TerraformName: "id", GoName: "ID"},
			{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID"},
		},
	}

	got := pathExpr(resource, op)
	assertContains(t, got, `fmt.Sprintf("/m/%s/p/%s/lib/breakers/%s", model.GroupID.ValueString(), resolvePackIDForRestAPI(ctx, a.client, model.GroupID.ValueString(), model.Pack.ValueString()), model.ID.ValueString())`)
}

func TestExampleUsageUsesCuratedSourceExample(t *testing.T) {
	resource := parser.ResourceDef{
		Name:     "source",
		FileStem: "source",
		TypeName: "criblio_source",
		OneOfVariants: []parser.OneOfVariantDef{
			{GoName: "InputHttp"},
		},
	}

	got := exampleUsage(resource)
	assertContains(t, got, `resource "criblio_source" "my_http_source"`)
	assertContains(t, got, `resource "criblio_source" "my_source"`)
	assertNotContains(t, got, `input_appscope = {`)
}

func TestExampleUsagePrefersCuratedPackExample(t *testing.T) {
	resource := parser.ResourceDef{
		Name:     "packroutes",
		FileStem: "pack_routes",
		TypeName: "criblio_pack_routes",
		Create: parser.OperationDef{
			Examples: []parser.ExampleDef{
				{
					Name: "upstream",
					Value: map[string]any{
						"groupId": "Cribl",
						"pack":    "observability-pack",
					},
				},
			},
		},
	}

	got := exampleUsage(resource)
	assertContains(t, got, `resource "criblio_pack" "routes_pack"`)
	assertContains(t, got, `group_id = "default"`)
	assertNotContains(t, got, `group_id = "Cribl"`)
}

func TestGeneratedImportUsesPathParams(t *testing.T) {
	resource := parser.ResourceDef{
		FileStem: "lakehouse_dataset_connection",
		TypeName: "criblio_lakehouse_dataset_connection",
		Fields: []parser.FieldDef{
			{TerraformName: "lakehouse_id", PathParam: true},
			{TerraformName: "lake_dataset_id", PathParam: true},
		},
	}

	block := generatedImportBlock(resource)
	assertContains(t, block, `lakehouse_id = "lakehouse-01"`)
	assertContains(t, block, `lake_dataset_id = "web-logs"`)
	assertNotContains(t, block, `group_id`)
	assertNotContains(t, block, `cert-001`)

	command := generatedImportCommand(resource)
	assertContains(t, command, `"lakehouse_id": "lakehouse-01"`)
	assertContains(t, command, `"lake_dataset_id": "web-logs"`)
	assertNotContains(t, command, `cert-001`)
}

func TestGeneratedJSONImportPreservesPathParams(t *testing.T) {
	resource := parser.ResourceDef{
		StructName: "Source",
		Fields: []parser.FieldDef{
			{TerraformName: "group_id", GoName: "GroupID", PathParam: true},
			{TerraformName: "id", GoName: "ID", PathParam: true},
		},
	}

	content := renderTemplate(t, "resource", resource)
	assertContains(t, content, "applySourceAPIToState(apiModel, &model, true, true)")
}

func TestResourceCreateCanBeDisabled(t *testing.T) {
	resource := parser.ResourceDef{
		StructName:            "DeprecatedResource",
		CreateDisabledMessage: "New resources are disabled; import an existing resource instead.",
	}

	content := renderTemplate(t, "resource", resource)

	assertContains(t, content, `resp.Diagnostics.AddError("Resource creation is disabled", "New resources are disabled; import an existing resource instead.")`)
	assertNotContains(t, content, `r.api.Create(ctx, model)`)
	assertContains(t, content, `func (r *DeprecatedResourceResource) Update`)
	assertContains(t, content, `func (r *DeprecatedResourceResource) Delete`)
}

func TestSearchResourcePathUsesInternalDefaultSearchGroup(t *testing.T) {
	resource := parser.ResourceDef{
		Name:       "search_saved_query",
		FileStem:   "search_saved_query",
		TypeName:   "criblio_search_saved_query",
		StructName: "SearchSavedQuery",
		Create: parser.OperationDef{
			Path: "/m/{groupId}/search/saved",
			PathParams: []parser.FieldDef{
				{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID", Type: "string", PathParam: true},
			},
		},
		Read: parser.OperationDef{
			Path: "/m/{groupId}/search/saved/{id}",
			PathParams: []parser.FieldDef{
				{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID", Type: "string", PathParam: true},
				{APIName: "id", TerraformName: "id", GoName: "ID", Type: "string", PathParam: true},
			},
		},
		Fields: []parser.FieldDef{
			{APIName: "id", TerraformName: "id", GoName: "ID", Type: "string", Required: true},
		},
	}

	content, err := executeTemplate("client", resource)
	if err != nil {
		t.Fatalf("executeTemplate returned error: %v", err)
	}
	got := string(content)

	assertNotContains(t, got, `"group_id": schema.StringAttribute{`)
	assertNotContains(t, got, `model.GroupID.ValueString()`)
	assertContains(t, got, `fmt.Sprintf("/m/%s/search/saved", "default_search")`)
	assertContains(t, got, `fmt.Sprintf("/m/%s/search/saved/%s", "default_search", model.ID.ValueString())`)
}

func TestNotificationResourcePathUsesCompatibleGroupFallback(t *testing.T) {
	resource := parser.ResourceDef{
		Name:       "notification",
		FileStem:   "notification",
		TypeName:   "criblio_notification",
		StructName: "Notification",
		Create: parser.OperationDef{
			Path: "/m/{groupId}/notifications",
			PathParams: []parser.FieldDef{
				{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID", Type: "string", PathParam: true},
			},
		},
		Read: parser.OperationDef{
			Path: "/m/{groupId}/notifications/{id}",
			PathParams: []parser.FieldDef{
				{APIName: "groupId", TerraformName: "group_id", GoName: "GroupID", Type: "string", PathParam: true},
				{APIName: "id", TerraformName: "id", GoName: "ID", Type: "string", PathParam: true},
			},
		},
		Fields: []parser.FieldDef{
			{APIName: "group", TerraformName: "group", GoName: "Group", Type: "string", Optional: true, Computed: true},
			{APIName: "id", TerraformName: "id", GoName: "ID", Type: "string", Required: true, PathParam: true},
		},
	}

	content, err := executeTemplate("client", resource)
	if err != nil {
		t.Fatalf("executeTemplate returned error: %v", err)
	}
	got := string(content)

	assertContains(t, got, `fmt.Sprintf("/m/%s/notifications", notificationGroupID(model))`)
	assertContains(t, got, `fmt.Sprintf("/m/%s/notifications/%s", notificationGroupID(model), model.ID.ValueString())`)
	assertNotContains(t, got, `model.GroupID.ValueString()`)
	assertContains(t, got, `func notificationGroupID(model NotificationModel) string`)
	assertContains(t, got, `return "default"`)

	resourceContent, err := executeTemplate("resource", resource)
	if err != nil {
		t.Fatalf("executeTemplate returned error: %v", err)
	}
	got = string(resourceContent)

	assertContains(t, got, `Group string `+"`json:\"group\"`")
	assertContains(t, got, `GroupID string `+"`json:\"group_id\"`")
	assertContains(t, got, `model.Group = types.StringValue(data.Group)`)
	assertNotContains(t, got, `resource.ImportStatePassthroughID`)
}

func TestResourceSchemaUsesPlanModifierHook(t *testing.T) {
	resource := parser.ResourceDef{
		Name:       "collector",
		FileStem:   "collector",
		TypeName:   "criblio_collector",
		StructName: "Collector",
		Fields: []parser.FieldDef{
			{
				APIName:          "environment",
				TerraformName:    "environment",
				GoName:           "Environment",
				Type:             "string",
				Optional:         true,
				Computed:         true,
				PlanModifierHook: "collectorEnvironmentPlanModifiers",
			},
		},
	}

	content, err := executeTemplate("resource", resource)
	if err != nil {
		t.Fatalf("executeTemplate returned error: %v", err)
	}
	got := string(content)

	assertContains(t, got, `PlanModifiers: collectorEnvironmentPlanModifiers(),`)
	assertNotContains(t, got, `PlanModifiers: []planmodifier.String{`)
}

func TestCollectorMarshalIncludesSavedJobType(t *testing.T) {
	resource := parser.ResourceDef{
		Name:       "collector",
		FileStem:   "collector",
		TypeName:   "criblio_collector",
		StructName: "Collector",
		OneOfVariants: []parser.OneOfVariantDef{{
			GoName:        "InputCollectorRest",
			TerraformName: "input_collector_rest",
			ModelName:     "InputCollectorRestModel",
		}},
		Fields: []parser.FieldDef{
			{
				APIName:       "id",
				TerraformName: "id",
				GoName:        "ID",
				Type:          "string",
				Required:      true,
				RequestField:  true,
			},
		},
	}

	content, err := executeTemplate("types", resource)
	if err != nil {
		t.Fatalf("executeTemplate returned error: %v", err)
	}
	got := string(content)

	assertContains(t, got, `output["type"] = "collection"`)
	assertContains(t, got, `input, ok := output["input"].(map[string]any)`)
	assertContains(t, got, `input["type"] = "collection"`)
}

func TestPrimitiveArrayFieldsPreserveElementTypes(t *testing.T) {
	resource := parser.ResourceDef{
		Name:       "array_resource",
		FileStem:   "array_resource",
		TypeName:   "criblio_array_resource",
		StructName: "ArrayResource",
		Fields: []parser.FieldDef{
			{APIName: "codes", TerraformName: "codes", GoName: "Codes", Type: "array", ElementType: "integer", Optional: true},
			{APIName: "ratios", TerraformName: "ratios", GoName: "Ratios", Type: "array", ElementType: "number", Optional: true},
			{APIName: "flags", TerraformName: "flags", GoName: "Flags", Type: "array", ElementType: "boolean", Optional: true},
			{APIName: "names", TerraformName: "names", GoName: "Names", Type: "array", ElementType: "string", Optional: true},
		},
	}

	resourceContent := renderTemplate(t, "resource", resource)
	assertContains(t, resourceContent, "ElementType: types.Int64Type,")
	assertContains(t, resourceContent, "ElementType: types.Float64Type,")
	assertContains(t, resourceContent, "ElementType: types.BoolType,")
	assertContains(t, resourceContent, "ElementType: types.StringType,")

	typesContent := renderTemplate(t, "types", resource)
	assertContains(t, typesContent, "Codes []int64")
	assertContains(t, typesContent, "Ratios []float64")
	assertContains(t, typesContent, "Flags []bool")
	assertContains(t, typesContent, "Names []string")
	assertContains(t, typesContent, "types.ListValueFrom(context.Background(), types.Int64Type, input.Codes)")
	assertContains(t, typesContent, "types.ListValueFrom(context.Background(), types.Float64Type, input.Ratios)")
	assertContains(t, typesContent, "types.ListValueFrom(context.Background(), types.BoolType, input.Flags)")
	assertContains(t, typesContent, "types.ListValueFrom(context.Background(), types.StringType, input.Names)")
}

func TestObjectAsJSONAndMapNestedFields(t *testing.T) {
	resource := parser.ResourceDef{
		Name:       "pipeline",
		FileStem:   "pipeline",
		TypeName:   "criblio_pipeline",
		StructName: "Pipeline",
		Fields: []parser.FieldDef{
			{
				APIName:       "functions",
				TerraformName: "functions",
				GoName:        "Functions",
				Type:          "array",
				ElementType:   "object",
				Fields: []parser.FieldDef{
					{
						APIName:          "conf",
						TerraformName:    "conf",
						GoName:           "Conf",
						Type:             "object",
						CustomType:       "jsontypes.NormalizedType{}",
						ObjectAsJSON:     true,
						PlanModifierHook: "pipelineConfPlanModifiers",
						NotNull:          true,
						ValidJSON:        true,
						Description:      "Function configuration as JSON.",
					},
					{
						APIName:       "id",
						TerraformName: "id",
						GoName:        "ID",
						Type:          "string",
						NotNull:       true,
						Description:   "Function ID.",
					},
				},
				NestedAttrTypes: "PipelineFunctionsAttrTypes",
			},
			{
				APIName:       "groups",
				TerraformName: "groups",
				GoName:        "Groups",
				Type:          "object",
				ElementType:   "object",
				Fields: []parser.FieldDef{
					{APIName: "name", TerraformName: "name", GoName: "Name", Type: "string", NotNull: true, Description: "Group name"},
				},
				NestedAttrTypes: "PipelineGroupsAttrTypes",
			},
			{
				APIName:       "params",
				TerraformName: "params",
				GoName:        "Params",
				Type:          "object",
				CustomType:    "jsontypes.NormalizedType{}",
				ObjectAsJSON:  true,
				ValidJSON:     true,
				SuppressDiff:  true,
				Description:   "Parameters as JSON.",
			},
		},
	}

	resourceContent := renderTemplate(t, "resource", resource)
	assertContains(t, resourceContent, `"conf": schema.StringAttribute{`)
	assertContains(t, resourceContent, `"params": schema.StringAttribute{`)
	assertContains(t, resourceContent, `CustomType: jsontypes.NormalizedType{},`)
	assertContains(t, resourceContent, `PlanModifiers: pipelineConfPlanModifiers(),`)
	assertContains(t, resourceContent, `PlanModifiers: []planmodifier.String{`)
	assertContains(t, resourceContent, `Validators: []validator.String{`)
	assertContains(t, resourceContent, `custom_stringvalidators.NotNull(),`)
	assertContains(t, resourceContent, `custom_validators.IsValidJSON(),`)
	assertContains(t, resourceContent, `"groups": schema.MapNestedAttribute{`)
	assertContains(t, resourceContent, `state.Groups = types.MapNull(types.ObjectType{AttrTypes: PipelineGroupsAttrTypes()})`)
	assertNotContains(t, resourceContent, `state.Groups = types.MapNull(types.StringType)`)
	assertNotContains(t, resourceContent, `state.Params = types.MapNull(types.StringType)`)
	assertNotContains(t, resourceContent, `state.Params.ElementType(context.Background())`)
	assertContains(t, resourceContent, `PipelineValueWithKnownNulls(state.Conf, types.ObjectType{AttrTypes: PipelineConfAttrTypes()})`)
	assertNotContains(t, resourceContent, `ElementType:   types.StringType,`)

	docsContent := renderTemplate(t, "doc", resource)
	assertContains(t, docsContent, "`conf` (String)")
	assertContains(t, docsContent, "`id` (String) Function ID. Not Null")
	assertContains(t, docsContent, "`groups` (Attributes Map)")
	assertContains(t, docsContent, "`name` (String) Group name Not Null")

	typesContent := renderTemplate(t, "types", resource)
	assertContains(t, typesContent, `Conf jsontypes.Normalized`)
	assertContains(t, typesContent, `Conf any `+"`json:\"conf,omitempty\"`")
	assertContains(t, typesContent, `types.MapType{ElemType: types.ObjectType{AttrTypes: PipelineGroupsAttrTypes()}}`)
	assertContains(t, typesContent, `value, err = PipelineObjectJSONFromTerraformValue(attribute)`)
	assertContains(t, typesContent, `if typ.Equal(jsontypes.NormalizedType{}) {`)
	assertContains(t, typesContent, `return jsontypes.NewNormalizedValue(string(raw)), nil`)
	assertContains(t, typesContent, `func PipelineValueWithKnownNulls(value attr.Value, typ attr.Type) (attr.Value, error)`)
	assertContains(t, typesContent, `types.MapType{ElemType: types.ObjectType{AttrTypes: PipelineGroupsAttrTypes()}}`)
}

func TestPatternValidator(t *testing.T) {
	resource := parser.ResourceDef{
		Name:       "notification_target",
		FileStem:   "notification_target",
		TypeName:   "criblio_notification_target",
		StructName: "NotificationTarget",
		Fields: []parser.FieldDef{{
			APIName:       "url",
			TerraformName: "url",
			GoName:        "URL",
			Type:          "string",
			Optional:      true,
			Pattern:       `^https?://[a-zA-Z0-9-.]+`,
		}},
	}

	content := renderTemplate(t, "resource", resource)
	assertContains(t, content, `"regexp"`)
	assertContains(t, content, `"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"`)
	assertContains(t, content, "stringvalidator.RegexMatches(regexp.MustCompile(`^https?://[a-zA-Z0-9-.]+`), \"must match pattern ^https?://[a-zA-Z0-9-.]+\")")
}

func TestOpenAPIConstraintValidators(t *testing.T) {
	minLength, maxLength := 2, 12
	minItems, maxItems := 1, 3
	elementMinLength := 1
	resource := parser.ResourceDef{
		Name:       "constraints",
		FileStem:   "constraints",
		TypeName:   "criblio_constraints",
		StructName: "Constraints",
		Fields: []parser.FieldDef{
			{TerraformName: "name", GoName: "Name", Type: "string", Optional: true, MinLength: &minLength, MaxLength: &maxLength},
			{TerraformName: "count", GoName: "Count", Type: "integer", Optional: true, Minimum: "1", Maximum: "10"},
			{TerraformName: "ratio", GoName: "Ratio", Type: "number", Optional: true, Minimum: "0.25"},
			{TerraformName: "items", GoName: "Items", Type: "array", ElementType: "string", Optional: true, MinItems: &minItems, MaxItems: &maxItems, UniqueItems: true, ElementPattern: `^[a-z]+$`, ElementMinLength: &elementMinLength},
		},
	}

	content := renderTemplate(t, "resource", resource)
	assertContains(t, content, `"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"`)
	assertContains(t, content, `"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"`)
	assertContains(t, content, `"github.com/hashicorp/terraform-plugin-framework-validators/float64validator"`)
	assertContains(t, content, `"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"`)
	assertContains(t, content, "stringvalidator.UTF8LengthBetween(2, 12)")
	assertContains(t, content, "int64validator.Between(1, 10)")
	assertContains(t, content, "float64validator.AtLeast(0.25)")
	assertContains(t, content, "listvalidator.SizeBetween(1, 3)")
	assertContains(t, content, "listvalidator.UniqueValues()")
	assertContains(t, content, "listvalidator.ValueStringsAre(stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z]+$`)")
	assertContains(t, content, "stringvalidator.UTF8LengthAtLeast(1)")
}

func TestRestWriteCall(t *testing.T) {
	tests := []struct {
		method string
		want   string
	}{
		{method: "POST", want: "Post"},
		{method: "PATCH", want: "Patch"},
		{method: "PUT", want: "Put"},
	}

	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			got := restWriteCall(parser.OperationDef{Method: tt.method})
			if got != tt.want {
				t.Fatalf("restWriteCall(%q) = %q, want %q", tt.method, got, tt.want)
			}
		})
	}
}

func parseFixture(t *testing.T) []parser.ResourceDef {
	t.Helper()
	resources, err := parser.ParseFile(filepath.Join("testdata", "fixture.yml"))
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}
	return resources
}

func resourceByName(t *testing.T, resources []parser.ResourceDef, name string) parser.ResourceDef {
	t.Helper()
	for _, resource := range resources {
		if resource.Name == name {
			return resource
		}
	}
	t.Fatalf("resource %q not found", name)
	return parser.ResourceDef{}
}

func renderTemplate(t *testing.T, kind string, resource parser.ResourceDef) string {
	t.Helper()
	content, err := executeTemplate(kind, resource)
	if err != nil {
		t.Fatalf("executeTemplate returned error: %v", err)
	}
	return string(content)
}

func hasSkipped(files []renderedFile, path string) bool {
	for _, file := range files {
		if file.Path == path && file.Skipped {
			return true
		}
	}
	return false
}

func TestStrictForceNewPlanModifier(t *testing.T) {
	field := parser.FieldDef{Type: "string", ForceNew: true, StrictForceNew: true}
	calls := planModifierCalls(field)
	if len(calls) != 1 || calls[0] != "stringplanmodifier.RequiresReplace()" {
		t.Fatalf("plan modifier calls = %v", calls)
	}
}

// A Dataset plan must keep computed values instead of reporting them as
// "(known after apply)" whenever anything changes (issue #246): block
// attributes carry UseStateForUnknown, and the hoisted attributes, which mirror
// block values, are projected by ModifyPlan.
func TestSearchDatasetPlanKeepsComputedValues(t *testing.T) {
	hoisted := parser.FieldDef{APIName: "id", TerraformName: "id", GoName: "ID", Type: "string", Computed: true}
	blockID := parser.FieldDef{
		APIName: "id", TerraformName: "id", GoName: "ID", Type: "string",
		Optional: true, Computed: true, UseStateForUnknown: true,
	}
	definition := parser.ResourceDef{
		Name: "SearchDataset", StructName: "SearchDataset", TypeName: "criblio_search_dataset",
		Fields: []parser.FieldDef{hoisted},
		OneOfVariants: []parser.OneOfVariantDef{{
			TerraformName: "cribl_search_dataset", GoName: "DatasetCriblSearch",
			ModelName: "DatasetCriblSearchModel", RequestField: true,
			Fields: []parser.FieldDef{
				blockID,
				{
					APIName: "viewName", TerraformName: "view_name", GoName: "ViewName", Type: "string",
					Optional: true, Computed: true, UseStateForUnknown: true,
				},
				{
					APIName: "timeCreated", TerraformName: "time_created", GoName: "TimeCreated", Type: "integer",
					Optional: true, Computed: true, UseStateForUnknown: true,
				},
				{
					APIName: "storageClasses", TerraformName: "storage_classes", GoName: "StorageClasses",
					Type: "array", ElementType: "string", Optional: true, Computed: true, UseStateForUnknown: true,
				},
				{
					APIName: "metadata", TerraformName: "metadata", GoName: "Metadata", Type: "object",
					Optional: true, Computed: true, UseStateForUnknown: true,
					NestedAttrTypes: "DatasetCriblSearchMetadataAttrTypes",
					Fields: []parser.FieldDef{{
						APIName: "earliest", TerraformName: "earliest", GoName: "Earliest", Type: "string",
						Optional: true, Computed: true, UseStateForUnknown: true,
					}},
				},
				{
					APIName: "cacheConnectionInfo", TerraformName: "cache_connection_info",
					GoName: "CacheConnectionInfo", Type: "object", Optional: true, Computed: true,
					NestedAttrTypes: "DatasetCriblSearchCacheConnectionInfoAttrTypes",
					Fields: []parser.FieldDef{{
						APIName: "cacheRef", TerraformName: "cache_ref", GoName: "CacheRef", Type: "string",
						Optional: true, Computed: true,
					}},
				},
			},
		}},
	}
	content := renderTemplate(t, "resource", definition)
	assertContains(t, content, "mirrorSearchDatasetHoistedAttributes(ctx, root, resp)")
	// Updates must send only configured values, not the prior values the plan holds.
	assertContains(t, content, "searchDatasetUpdateRequest(ctx, req.Config, plan)")
	assertContains(t, content, "r.api.Update(ctx, requestModel)")
	for _, call := range []string{
		"stringplanmodifier.UseStateForUnknown()",
		"int64planmodifier.UseStateForUnknown()",
		"listplanmodifier.UseStateForUnknown()",
		"objectplanmodifier.UseStateForUnknown()",
	} {
		assertContains(t, content, call)
	}
	// Every kind above needs its own import.
	for _, kind := range []string{"int64planmodifier", "listplanmodifier", "objectplanmodifier"} {
		assertContains(t, content, "resource/schema/"+kind+`"`)
	}
	// An attribute the API can start returning during the same apply must keep
	// resolving at apply time, as must the hoisted mirror.
	cacheConnectionInfo := content[strings.Index(content, `"cache_connection_info": schema`):]
	assertNotContains(t, cacheConnectionInfo[:strings.Index(cacheConnectionInfo, `"cache_ref"`)], "PlanModifiers")
	assertNotContains(t, content[:strings.Index(content, `"cribl_search_dataset": schema`)], "PlanModifiers")
}

func TestStringConflictValidator(t *testing.T) {
	field := parser.FieldDef{Type: "string", ConflictsWith: "source"}
	calls := stringValidatorCalls(field)
	if len(calls) != 1 || calls[0] != `stringvalidator.ConflictsWith(path.MatchRoot("source"))` {
		t.Fatalf("validator calls = %v", calls)
	}
}

func assertContains(t *testing.T, content, want string) {
	t.Helper()
	if !strings.Contains(content, want) {
		t.Fatalf("expected content to contain %q", want)
	}
}

func assertNotContains(t *testing.T, content, want string) {
	t.Helper()
	if strings.Contains(content, want) {
		t.Fatalf("expected content not to contain %q", want)
	}
}

func TestMonitoringJSONAndDataSourceDocs(t *testing.T) {
	definition := parser.ResourceDef{
		Name: "NotificationPolicy", FileStem: "notification_policy", StructName: "NotificationPolicy", TypeName: "criblio_notification_policy",
		ListFileStem: "notification_policies", ListStructName: "NotificationPolicies", ListTypeName: "criblio_notification_policies",
		Create: parser.OperationDef{Path: "/notification-policies"}, List: parser.OperationDef{Path: "/notification-policies"},
		GenerateDataSourceDocs: true, RefreshFromAPI: true,
		Fields: []parser.FieldDef{
			{APIName: "id", TerraformName: "id", GoName: "ID", Type: "string", Required: true, PathParam: true, ForceNew: true, RequestField: true},
			{APIName: "conditions", TerraformName: "conditions", GoName: "Conditions", Type: "array", ElementType: "string", Required: true, RequestField: true, CustomType: "jsontypes.NormalizedType{}", ObjectAsJSON: true},
		},
	}
	resource := renderTemplate(t, "resource", definition)
	assertContains(t, resource, `"conditions": schema.StringAttribute{`)
	assertNotContains(t, resource, `state.Conditions.ElementType`)
	assertContains(t, resource, "model = *apiModel")
	types := renderTemplate(t, "types", definition)
	assertContains(t, types, "Conditions any")
	assertContains(t, types, "NotificationPolicyObjectJSONFromTerraformValue(m.Conditions)")
	single := dataSourceDocSchema(definition, false)
	assertContains(t, single, "### Required\n\n- `id`")
	assertContains(t, single, "### Read-Only\n\n- `conditions` (String)")
	list := dataSourceDocSchema(definition, true)
	assertContains(t, list, "### Read-Only\n\n- `items`")
	assertNotContains(t, list, "Optional:")
	files := outputFiles(definition)
	var count int
	for _, file := range files {
		if strings.HasSuffix(file.Kind, "source_doc") {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("generated data source docs = %d, want 2", count)
	}
	definition.GenerateDataSourceDocs = false
	for _, file := range outputFiles(definition) {
		if file.Kind == "data_source_doc" {
			t.Fatal("single-object data source docs must remain untouched without opting in")
		}
	}
}
