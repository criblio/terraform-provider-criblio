package parser

import (
	"path/filepath"
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestBodylessCreateUsesResponseSchema(t *testing.T) {
	defs, err := Parse([]byte(`openapi: 3.1.0
info: {title: Test, version: '1'}
paths:
  /ai/settings/dataset-intelligence/{datasetId}:
    post:
      x-terraform-resource: true
      x-terraform-resource-name: SearchDatasetIntelligence
      x-terraform-validate-required-unions: true
      parameters: [{name: datasetId, in: path, required: true, schema: {type: string}}]
      responses:
        '201':
          description: Processing envelope
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Intelligence'}
    get:
      x-terraform-read: SearchDatasetIntelligence
      parameters: [{name: datasetId, in: path, required: true, schema: {type: string}}]
      responses:
        '200':
          description: Current envelope
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Intelligence'}
components:
  schemas:
    Intelligence:
      type: object
      required: [datasetId, status]
      properties:
        datasetId: {type: string}
        status: {type: string, readOnly: true}
        content: {type: string, readOnly: true}
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != 1 || defs[0].SchemaName != "Intelligence" || defs[0].Create.RequestSchema != "" {
		t.Fatalf("unexpected bodyless resource definition: %+v", defs)
	}
	if !defs[0].ValidateRequiredUnions {
		t.Fatal("required-union validation annotation was not preserved")
	}
	id := fieldByTFName(t, defs[0].Fields, "dataset_id")
	if !id.Required || id.Computed || !id.ForceNew || !id.PathParam {
		t.Fatalf("unexpected identity semantics: %+v", id)
	}
	for _, name := range []string{"status", "content"} {
		field := fieldByTFName(t, defs[0].Fields, name)
		if !field.Computed || field.Required || field.Optional {
			t.Fatalf("%s must be read-only: %+v", name, field)
		}
	}
}

func TestFixedQuerySelectorDoesNotBecomeConfiguration(t *testing.T) {
	selector := FieldDef{APIName: "engine", TerraformName: "engine", GoName: "Engine", QueryParam: true, FixedValue: "handlebars"}
	fields := appendQueryParams([]FieldDef{{APIName: "engine", TerraformName: "engine", Computed: true}}, []FieldDef{selector})
	if len(fields) != 1 || !fields[0].Computed || fields[0].Optional || fields[0].Required || fields[0].QueryParam {
		t.Fatalf("fixed routing selector changed the API-owned property: %+v", fields)
	}
	if fields := appendQueryParams(nil, []FieldDef{selector}); len(fields) != 0 {
		t.Fatalf("fixed routing selector became a Terraform field: %+v", fields)
	}
}

func TestApplyDiscriminatorMappingEnum(t *testing.T) {
	var schema yaml.Node
	err := yaml.Unmarshal([]byte(`
type: object
x-terraform-discriminator-mapping-validator: true
properties:
  id:
    type: string
discriminator:
  propertyName: id
  mapping:
    serde: "#/components/schemas/PipelineFunctionSerde"
    eval: "#/components/schemas/PipelineFunctionEval"
`), &schema)
	if err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}

	fields := []FieldDef{{APIName: "id", Type: "string"}}
	applyDiscriminatorMappingEnum(schema.Content[0], fields)

	if !fields[0].ValidateEnum {
		t.Fatal("discriminator property enum validation is disabled")
	}
	if want := []string{"eval", "serde"}; !slices.Equal(fields[0].Enum, want) {
		t.Fatalf("enum = %v, want %v", fields[0].Enum, want)
	}
}

func TestMakeCollectorVariantsOptionalComputedPreservesRequiredInput(t *testing.T) {
	variants := []OneOfVariantDef{{
		Fields: []FieldDef{
			{TerraformName: "id", Required: true},
			{TerraformName: "input", Type: "object", Required: true},
			{TerraformName: "collector", Type: "object", Required: true},
		},
	}}

	makeCollectorVariantsOptionalComputed(variants)

	id := fieldByTFName(t, variants[0].Fields, "id")
	if id.Required || !id.Optional || !id.Computed {
		t.Fatalf("id flags = required:%v optional:%v computed:%v", id.Required, id.Optional, id.Computed)
	}
	input := fieldByTFName(t, variants[0].Fields, "input")
	if !input.Required || input.Optional || input.Computed || input.OptionalComputed {
		t.Fatalf("input flags = required:%v optional:%v computed:%v optionalComputed:%v", input.Required, input.Optional, input.Computed, input.OptionalComputed)
	}
	collector := fieldByTFName(t, variants[0].Fields, "collector")
	if collector.Required || !collector.Optional || !collector.Computed {
		t.Fatalf("collector flags = required:%v optional:%v computed:%v", collector.Required, collector.Optional, collector.Computed)
	}
}

func TestAppendQueryParamsDoesNotForceReplaceUpdateableField(t *testing.T) {
	fields := []FieldDef{
		{TerraformName: "pipeline", UpdateField: true},
		{TerraformName: "id", UpdateField: true, ForceNew: true},
	}
	params := []FieldDef{
		{TerraformName: "pipeline", ForceNew: true, QueryParam: true},
		{TerraformName: "id", ForceNew: true, QueryParam: true},
		{TerraformName: "create_token", ForceNew: true, QueryParam: true},
	}

	got := appendQueryParams(fields, params)

	pipeline := fieldByTFName(t, got, "pipeline")
	if pipeline.ForceNew || !pipeline.QueryParam {
		t.Fatalf("updateable query field flags = forceNew:%v query:%v", pipeline.ForceNew, pipeline.QueryParam)
	}
	id := fieldByTFName(t, got, "id")
	if !id.ForceNew {
		t.Fatal("existing identity field must remain force-new")
	}
	createToken := fieldByTFName(t, got, "create_token")
	if !createToken.ForceNew {
		t.Fatal("query-only create field must remain force-new")
	}
}

func TestParseCertificateResource(t *testing.T) {
	resources, err := ParseFile(filepath.Join("..", "testdata", "fixture.yml"))
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}

	certificate := resourceByName(t, resources, "certificate")
	if certificate.Create.Path != "/m/{groupId}/system/certificates" {
		t.Fatalf("create path = %q", certificate.Create.Path)
	}
	if certificate.Read.Path != "/m/{groupId}/system/certificates/{id}" {
		t.Fatalf("read path = %q", certificate.Read.Path)
	}
	if certificate.Delete.DeleteHook != "deleteCertificateSoft" {
		t.Fatalf("delete hook = %q", certificate.Delete.DeleteHook)
	}
	if len(certificate.Create.Examples) != 1 {
		t.Fatalf("create example count = %d", len(certificate.Create.Examples))
	}
	if certificate.Create.Examples[0].Name != "CertificateCreateExample" {
		t.Fatalf("create example name = %q", certificate.Create.Examples[0].Name)
	}

	groupID := fieldByTFName(t, certificate.Fields, "group_id")
	if !groupID.Required || !groupID.ForceNew || !groupID.PathParam {
		t.Fatalf("group_id flags = required:%v forceNew:%v pathParam:%v", groupID.Required, groupID.ForceNew, groupID.PathParam)
	}

	id := fieldByTFName(t, certificate.Fields, "id")
	if !id.Required || !id.ForceNew || !id.SuppressDiff {
		t.Fatalf("id flags = required:%v forceNew:%v suppressDiff:%v", id.Required, id.ForceNew, id.SuppressDiff)
	}

	privKey := fieldByTFName(t, certificate.Fields, "priv_key")
	if !privKey.Sensitive || !privKey.PreferState || privKey.ApplyStrategy != "stringFromAPIOrPrior" {
		t.Fatalf("priv_key flags = sensitive:%v prefer:%v strategy:%q", privKey.Sensitive, privKey.PreferState, privKey.ApplyStrategy)
	}

	passphrase := fieldByTFName(t, certificate.Fields, "passphrase")
	if !passphrase.Sensitive || !passphrase.PreferState || passphrase.ApplyStrategy != "stringFromAPIOrPrior" {
		t.Fatalf("passphrase flags = sensitive:%v prefer:%v strategy:%q", passphrase.Sensitive, passphrase.PreferState, passphrase.ApplyStrategy)
	}

	expiry := fieldByTFName(t, certificate.Fields, "cert_expiry_date")
	if !expiry.Computed || expiry.Optional || expiry.Required {
		t.Fatalf("cert_expiry_date flags = computed:%v optional:%v required:%v", expiry.Computed, expiry.Optional, expiry.Required)
	}

	inUse := fieldByTFName(t, certificate.Fields, "in_use")
	if !inUse.Computed || inUse.Type != "array" {
		t.Fatalf("in_use computed/type = %v/%q", inUse.Computed, inUse.Type)
	}

	args := fieldByTFName(t, certificate.Fields, "args")
	if args.Type != "array" || args.ElementType != "object" || args.ApplyStrategy != "preferState" || !args.SuppressDiff {
		t.Fatalf("args type/element/strategy/suppressDiff = %q/%q/%q/%v", args.Type, args.ElementType, args.ApplyStrategy, args.SuppressDiff)
	}
	if args.NestedModelName != "CertificateArgsModel" || args.NestedAPIModelName != "CertificateArgsAPIModel" {
		t.Fatalf("args nested model names = %q/%q", args.NestedModelName, args.NestedAPIModelName)
	}
	if len(args.Fields) != 2 {
		t.Fatalf("args nested field count = %d", len(args.Fields))
	}
	argName := fieldByTFName(t, args.Fields, "name")
	if !argName.Required || argName.Type != "string" || !argName.SuppressDiff {
		t.Fatalf("args.name required/type/suppressDiff = %v/%q/%v", argName.Required, argName.Type, argName.SuppressDiff)
	}

	renamed := fieldByTFName(t, certificate.Fields, "display_name")
	if renamed.APIName != "displayName" {
		t.Fatalf("renamed APIName = %q", renamed.APIName)
	}

	custom := fieldByTFName(t, certificate.Fields, "conf")
	if custom.CustomType != "jsontypes.NormalizedType{}" {
		t.Fatalf("custom type = %q", custom.CustomType)
	}

	if hasField(certificate.Fields, "ignored") {
		t.Fatalf("ignored field should not be present")
	}
}

func TestParseOneOfVariants(t *testing.T) {
	resources, err := ParseFile(filepath.Join("..", "testdata", "fixture.yml"))
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}

	destination := resourceByName(t, resources, "destination")
	if len(destination.OneOfVariants) != 3 {
		t.Fatalf("variant count = %d", len(destination.OneOfVariants))
	}
	azure := variantByName(t, destination.OneOfVariants, "OutputAzureBlob")
	if azure.DiscriminatorField != "kind" || azure.DiscriminatorValue != "azure" {
		t.Fatalf("Azure discriminator = %q:%q, want kind:azure", azure.DiscriminatorField, azure.DiscriminatorValue)
	}
	kindField := fieldByTFName(t, azure.Fields, "kind")
	if kindField.Required || !kindField.Optional || !kindField.Computed || !kindField.ValidateEnum {
		t.Fatalf("Azure kind flags = required:%v optional:%v computed:%v validateEnum:%v", kindField.Required, kindField.Optional, kindField.Computed, kindField.ValidateEnum)
	}
	elastic := variantByName(t, destination.OneOfVariants, "OutputElastic")
	if elastic.DiscriminatorValue != "elastic" {
		t.Fatalf("Elastic mapped discriminator = %q, want elastic", elastic.DiscriminatorValue)
	}
	elasticKind := fieldByTFName(t, elastic.Fields, "kind")
	if len(elasticKind.Enum) != 1 || elasticKind.Enum[0] != "elastic" || !elasticKind.ValidateEnum {
		t.Fatalf("Elastic kind enum = %#v, validateEnum:%v", elasticKind.Enum, elasticKind.ValidateEnum)
	}
	accountKey := fieldByTFName(t, azure.Fields, "account_key")
	if accountKey.ApplyStrategy != "stringFromAPIOrPrior" {
		t.Fatalf("account_key strategy = %q", accountKey.ApplyStrategy)
	}
	if hasField(azure.Fields, "__template_account_key") {
		t.Fatalf("__template_* fields should not be generated")
	}
	if hasField(azure.Fields, "__internal_flag") {
		t.Fatalf("__* internal fields should not be generated")
	}
}

func TestParseNestedPropertyOneOfVariants(t *testing.T) {
	var document yaml.Node
	err := yaml.Unmarshal([]byte(`
components:
  schemas:
    Monitor:
      type: object
      required:
        - detectionConfig
      properties:
        type:
          type: string
        detectionConfig:
          $ref: "#/components/schemas/DetectionConfig"
          x-terraform-discriminator-at-parent: true
    DetectionConfig:
      oneOf:
        - $ref: "#/components/schemas/AnomalyConfig"
        - $ref: "#/components/schemas/ChangeConfig"
      discriminator:
        propertyName: type
        mapping:
          anomaly: "#/components/schemas/AnomalyConfig"
          change: "#/components/schemas/ChangeConfig"
    AnomalyConfig:
      type: object
      properties:
        algorithm:
          type: string
    ChangeConfig:
      type: object
      properties:
        compareAgainst:
          type: string
`), &document)
	if err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}

	root := document.Content[0]
	components, ok := mappingValue(root, "components")
	if !ok {
		t.Fatal("components not found")
	}
	schemas, ok := mappingValue(components, "schemas")
	if !ok {
		t.Fatal("schemas not found")
	}
	monitor, ok := mappingValue(schemas, "Monitor")
	if !ok {
		t.Fatal("Monitor schema not found")
	}

	requestFields := map[string]bool{"detectionConfig": true}
	_, variants, err := parseSchemaFields("Monitor", monitor, schemas, requestFields, requestFields, nil)
	if err != nil {
		t.Fatalf("parseSchemaFields returned error: %v", err)
	}
	if len(variants) != 2 {
		t.Fatalf("variant count = %d, want 2", len(variants))
	}
	for _, variant := range variants {
		if variant.NestUnder != "detectionConfig" {
			t.Fatalf("%s NestUnder = %q, want detectionConfig", variant.APIName, variant.NestUnder)
		}
		if variant.DiscriminatorField != "type" {
			t.Fatalf("%s discriminator = %q, want type", variant.APIName, variant.DiscriminatorField)
		}
		if !variant.DiscriminatorAtParent {
			t.Fatalf("%s discriminator should be read from the parent", variant.APIName)
		}
		if !variant.RequestField || !variant.UpdateField {
			t.Fatalf("%s request/update eligibility was not retained", variant.APIName)
		}
		if !variant.ParentRequired {
			t.Fatalf("%s parent requiredness was not retained", variant.APIName)
		}
	}
}

func TestQualifyNestedVariantCollisions(t *testing.T) {
	variants := []OneOfVariantDef{
		{GoName: "Shared", ModelName: "SharedModel", TerraformName: "shared", NestUnder: "primaryConfig", Fields: []FieldDef{
			{NestedModelName: "SharedRefsModel", NestedAPIModelName: "SharedRefsAPIModel", NestedAttrTypes: "SharedRefsAttrTypes"},
		}},
		{GoName: "Shared", ModelName: "SharedModel", TerraformName: "shared", NestUnder: "fallbackConfig"},
		{GoName: "Unique", ModelName: "UniqueModel", TerraformName: "unique", NestUnder: "primaryConfig"},
	}

	qualifyNestedVariantCollisions(variants)

	if variants[0].GoName != "PrimaryConfigShared" || variants[0].ModelName != "PrimaryConfigSharedModel" || variants[0].TerraformName != "primary_config_shared" {
		t.Fatalf("first shared variant was not parent-qualified: %#v", variants[0])
	}
	if variants[1].GoName != "FallbackConfigShared" || variants[1].ModelName != "FallbackConfigSharedModel" || variants[1].TerraformName != "fallback_config_shared" {
		t.Fatalf("second shared variant was not parent-qualified: %#v", variants[1])
	}
	if variants[2].GoName != "Unique" || variants[2].TerraformName != "unique" {
		t.Fatalf("unique variant was unexpectedly renamed: %#v", variants[2])
	}
	field := variants[0].Fields[0]
	if field.NestedModelName != "PrimaryConfigSharedRefsModel" || field.NestedAPIModelName != "PrimaryConfigSharedRefsAPIModel" || field.NestedAttrTypes != "PrimaryConfigSharedRefsAttrTypes" {
		t.Fatalf("nested shared models were not parent-qualified: %#v", field)
	}
}

func TestAppendMissingOneOfVariantsDeduplicatesRequestAndResponse(t *testing.T) {
	existing := []OneOfVariantDef{{NestUnder: "config", SchemaName: "Shared", RequestField: true}}
	additional := []OneOfVariantDef{
		{NestUnder: "config", SchemaName: "Shared", ParentComputed: true},
		{NestUnder: "other", SchemaName: "Shared", ParentComputed: true},
	}

	got := appendMissingOneOfVariants(existing, additional)
	if len(got) != 2 {
		t.Fatalf("variant count = %d, want 2", len(got))
	}
	if got[0].NestUnder != "config" || !got[0].RequestField {
		t.Fatalf("request variant was not preserved: %#v", got[0])
	}
	if got[1].NestUnder != "other" || !got[1].ParentComputed {
		t.Fatalf("distinct response variant was not appended: %#v", got[1])
	}
}

func TestParseMappingRulesetBackwardCompatibleDefaults(t *testing.T) {
	resources, err := ParseFile(filepath.Join("..", "testdata", "fixture.yml"))
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}

	mappingRuleset := resourceByName(t, resources, "mapping_ruleset")
	id := fieldByTFName(t, mappingRuleset.Fields, "id")
	if id.Required || !id.Optional || !id.Computed {
		t.Fatalf("mapping ruleset id flags = required:%v optional:%v computed:%v", id.Required, id.Optional, id.Computed)
	}

	conf := fieldByTFName(t, mappingRuleset.Fields, "conf")
	functions := fieldByTFName(t, conf.Fields, "functions")
	functionID := fieldByTFName(t, functions.Fields, "id")
	if functionID.Required || !functionID.Optional || functionID.Computed {
		t.Fatalf("mapping function id flags = required:%v optional:%v computed:%v", functionID.Required, functionID.Optional, functionID.Computed)
	}
	final := fieldByTFName(t, functions.Fields, "final")
	if final.Required || !final.Optional || final.Computed {
		t.Fatalf("mapping function final flags = required:%v optional:%v computed:%v", final.Required, final.Optional, final.Computed)
	}
	if final.FixedValue != "" {
		t.Fatalf("mapping function final fixed value = %q", final.FixedValue)
	}
	functionConf := fieldByTFName(t, functions.Fields, "conf")
	add := fieldByTFName(t, functionConf.Fields, "add")
	name := fieldByTFName(t, add.Fields, "name")
	if name.Required || !name.Optional || name.Computed {
		t.Fatalf("mapping add name flags = required:%v optional:%v computed:%v", name.Required, name.Optional, name.Computed)
	}
	if name.FixedValue != "" {
		t.Fatalf("mapping add name fixed value = %q", name.FixedValue)
	}
}

func TestSearchResourcesHideGroupIDForBackwardCompatibility(t *testing.T) {
	resource := &ResourceDef{
		TypeName: "criblio_search_saved_query",
		Fields: []FieldDef{
			{
				APIName:       "groupId",
				TerraformName: "group_id",
				GoName:        "GroupID",
				Type:          "string",
				Required:      true,
				ForceNew:      true,
				PathParam:     true,
			},
		},
	}

	applyResourceCompatibility(resource)

	if hasField(resource.Fields, "group_id") {
		t.Fatalf("search group_id should be hidden from Terraform schema")
	}
}

func TestNotificationHidesGroupIDForBackwardCompatibility(t *testing.T) {
	resource := &ResourceDef{
		StructName: "Notification",
		TypeName:   "criblio_notification",
		Fields: []FieldDef{
			{
				APIName:       "groupId",
				TerraformName: "group_id",
				GoName:        "GroupID",
				Type:          "string",
				Required:      true,
				ForceNew:      true,
				PathParam:     true,
			},
		},
	}

	applyResourceCompatibility(resource)

	if hasField(resource.Fields, "group_id") {
		t.Fatalf("notification group_id should be hidden from Terraform schema")
	}
}

func TestNotificationTargetHidesGroupIDForBackwardCompatibility(t *testing.T) {
	resource := &ResourceDef{
		StructName: "NotificationTarget",
		TypeName:   "criblio_notification_target",
		Fields: []FieldDef{
			{
				APIName:       "groupId",
				TerraformName: "group_id",
				GoName:        "GroupID",
				Type:          "string",
				Required:      true,
				ForceNew:      true,
				PathParam:     true,
			},
			{
				APIName:       "type",
				TerraformName: "type",
				GoName:        "Type",
				Type:          "string",
				Required:      true,
			},
		},
	}

	applyResourceCompatibility(resource)

	if hasField(resource.Fields, "group_id") {
		t.Fatalf("notification target group_id should be hidden from Terraform schema")
	}
	targetType := fieldByTFName(t, resource.Fields, "type")
	if targetType.Required || !targetType.Optional || !targetType.Computed {
		t.Fatalf("notification target type flags = required:%v optional:%v computed:%v", targetType.Required, targetType.Optional, targetType.Computed)
	}
}

func TestParseFixedSingletonIdentity(t *testing.T) {
	resources, err := Parse([]byte(`
openapi: 3.1.0
paths:
  /m/{groupId}/routes/{id}:
    patch:
      x-terraform-resource: true
      x-terraform-resource-name: Routes
      x-terraform-read-after-write: true
      x-terraform-preserve-inputs-after-write: true
      parameters:
        - name: groupId
          in: path
          required: true
          schema:
            type: string
        - name: id
          in: path
          required: true
          schema:
            type: string
      requestBody:
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/Routes"
      responses:
        "200":
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/Routes"
components:
  schemas:
    Routes:
      type: object
      required:
        - id
        - routes
      properties:
        id:
          type: string
          const: default
          x-terraform-fixed-value: default
        routes:
          type: array
          items:
            type: string
`))
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}

	routes := resourceByName(t, resources, "Routes")
	id := fieldByTFName(t, routes.Fields, "id")
	if id.FixedValue != "default" {
		t.Fatalf("id fixed value = %q", id.FixedValue)
	}
	if id.Required || !id.Optional || !id.Computed || !id.PathParam || !id.ForceNew {
		t.Fatalf("id flags = required:%v optional:%v computed:%v path:%v force:%v", id.Required, id.Optional, id.Computed, id.PathParam, id.ForceNew)
	}
	if !routes.Create.PreserveInputsAfterWrite {
		t.Fatalf("routes preserve inputs after write = false")
	}
}

func TestParseCountedResourceResponseItem(t *testing.T) {
	resources, err := Parse([]byte(`
openapi: 3.1.0
paths:
  /apps:
    post:
      x-terraform-resource: true
      x-terraform-resource-name: App
      x-terraform-response-item: true
      requestBody:
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/AppRequest"
      responses:
        "200":
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/CountedApp"
  /apps/{id}:
    get:
      x-terraform-read: App
      x-terraform-response-item: true
      parameters:
        - name: id
          in: path
          required: true
          schema:
            type: string
      responses:
        "200":
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/CountedApp"
components:
  schemas:
    AppRequest:
      type: object
      properties:
        id:
          type: string
        source:
          type: string
    App:
      type: object
      properties:
        id:
          type: string
        source:
          type: string
        status:
          type: string
    CountedApp:
      type: object
      properties:
        count:
          type: integer
        items:
          type: array
          items:
            $ref: "#/components/schemas/App"
`))
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}

	app := resourceByName(t, resources, "App")
	if !app.Create.ResponseItem || !app.Read.ResponseItem {
		t.Fatalf("response item flags = create:%v read:%v", app.Create.ResponseItem, app.Read.ResponseItem)
	}
	if hasField(app.Fields, "count") || hasField(app.Fields, "items") {
		t.Fatalf("counted response envelope leaked into resource fields: %#v", app.Fields)
	}
	status := fieldByTFName(t, app.Fields, "status")
	if !status.Computed || status.Required || status.Optional {
		t.Fatalf("status flags = required:%v optional:%v computed:%v", status.Required, status.Optional, status.Computed)
	}
}

func TestParseActionResponse(t *testing.T) {
	resources, err := Parse([]byte(`
openapi: 3.1.0
paths:
  /version/commit:
    post:
      x-terraform-resource: true
      x-terraform-resource-name: Commit
      x-terraform-action: true
      x-terraform-action-response: true
      requestBody:
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/Commit"
components:
  schemas:
    Commit:
      type: object
      properties:
        message:
          type: string
        items:
          type: array
          x-terraform-computed: true
          x-terraform-computed-recursive: true
          x-terraform-list-attribute: true
          items:
            type: object
            required: [commit]
            properties:
              commit:
                type: string
      required:
        - message
`))
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}

	commit := resourceByName(t, resources, "Commit")
	if !commit.Action || !commit.ActionResponse {
		t.Fatalf("action flags = action:%v response:%v", commit.Action, commit.ActionResponse)
	}
	items := fieldByTFName(t, commit.Fields, "items")
	if !items.ListAttribute {
		t.Fatal("items list attribute = false")
	}
	createdCommit := fieldByTFName(t, items.Fields, "commit")
	if !createdCommit.Computed || createdCommit.Required || createdCommit.Optional {
		t.Fatalf("nested commit flags = required:%v optional:%v computed:%v", createdCommit.Required, createdCommit.Optional, createdCommit.Computed)
	}
}

func TestParseTerraformConflictsWith(t *testing.T) {
	field := FieldDef{}
	var property yaml.Node
	if err := yaml.Unmarshal([]byte("x-terraform-conflicts-with: source\n"), &property); err != nil {
		t.Fatalf("parse property: %v", err)
	}
	applyFieldAnnotations(&field, property.Content[0], false, true, false, false)
	if field.ConflictsWith != "source" {
		t.Fatalf("conflicts with = %q, want source", field.ConflictsWith)
	}
}

func TestPatternValidator(t *testing.T) {
	var property yaml.Node
	if err := yaml.Unmarshal([]byte("pattern: '^https?://example\\.com'\n"), &property); err != nil {
		t.Fatalf("parse property: %v", err)
	}
	got, err := patternValidator(property.Content[0], property.Content[0])
	if err != nil {
		t.Fatalf("pattern validator: %v", err)
	}
	if got != `^https?://example\.com` {
		t.Fatalf("pattern validator = %q, want %q", got, `^https?://example\.com`)
	}

	if err := yaml.Unmarshal([]byte("pattern: '^https?://'\nx-terraform-pattern-validator: false\n"), &property); err != nil {
		t.Fatalf("parse opted-out property: %v", err)
	}
	got, err = patternValidator(property.Content[0], property.Content[0])
	if err != nil {
		t.Fatalf("opted-out pattern validator: %v", err)
	}
	if got != "" {
		t.Fatalf("opted-out pattern validator = %q, want empty", got)
	}
}

func TestPatternValidatorResolvesReferencedSchema(t *testing.T) {
	var property yaml.Node
	if err := yaml.Unmarshal([]byte("$ref: '#/components/schemas/Identifier'\n"), &property); err != nil {
		t.Fatalf("parse property: %v", err)
	}
	var schema yaml.Node
	if err := yaml.Unmarshal([]byte("type: string\npattern: '^[a-z0-9_-]+$'\n"), &schema); err != nil {
		t.Fatalf("parse schema: %v", err)
	}

	got, err := patternValidator(property.Content[0], schema.Content[0])
	if err != nil {
		t.Fatalf("pattern validator: %v", err)
	}
	if got != `^[a-z0-9_-]+$` {
		t.Fatalf("pattern validator = %q, want %q", got, `^[a-z0-9_-]+$`)
	}
}

func TestPatternValidatorRejectsUnsupportedPattern(t *testing.T) {
	var property yaml.Node
	if err := yaml.Unmarshal([]byte("pattern: '^(?!internal).+$'\n"), &property); err != nil {
		t.Fatalf("parse property: %v", err)
	}

	_, err := patternValidator(property.Content[0], property.Content[0])
	if err == nil {
		t.Fatal("pattern validator accepted unsupported lookahead")
	}
}

func TestFieldConstraints(t *testing.T) {
	tests := []struct {
		name      string
		fieldType string
		schema    string
		check     func(t *testing.T, got constraints)
	}{
		{
			name:      "string length",
			fieldType: "string",
			schema:    "type: string\nminLength: 2\nmaxLength: 12\n",
			check: func(t *testing.T, got constraints) {
				if got.minLength == nil || *got.minLength != 2 || got.maxLength == nil || *got.maxLength != 12 {
					t.Fatalf("length constraints = %#v", got)
				}
			},
		},
		{
			name:      "integer range",
			fieldType: "integer",
			schema:    "type: integer\nminimum: -1\nmaximum: 42\n",
			check: func(t *testing.T, got constraints) {
				if got.minimum != "-1" || got.maximum != "42" {
					t.Fatalf("integer constraints = %#v", got)
				}
			},
		},
		{
			name:      "number range",
			fieldType: "number",
			schema:    "type: number\nminimum: 0.5\nmaximum: 9.5\n",
			check: func(t *testing.T, got constraints) {
				if got.minimum != "0.5" || got.maximum != "9.5" {
					t.Fatalf("number constraints = %#v", got)
				}
			},
		},
		{
			name:      "array cardinality",
			fieldType: "array",
			schema:    "type: array\nminItems: 1\nmaxItems: 3\nuniqueItems: true\n",
			check: func(t *testing.T, got constraints) {
				if got.minItems == nil || *got.minItems != 1 || got.maxItems == nil || *got.maxItems != 3 || !got.uniqueItems {
					t.Fatalf("array constraints = %#v", got)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var schema yaml.Node
			if err := yaml.Unmarshal([]byte(tt.schema), &schema); err != nil {
				t.Fatalf("parse schema: %v", err)
			}
			got, err := fieldConstraints(tt.fieldType, schema.Content[0], schema.Content[0])
			if err != nil {
				t.Fatalf("field constraints: %v", err)
			}
			tt.check(t, got)
		})
	}
}

func TestParseSearchDatasetCompatibility(t *testing.T) {
	resources, err := Parse([]byte(`
openapi: 3.1.0
paths:
  /m/default_search/search/datasets:
    post:
      x-terraform-resource: true
      x-terraform-resource-name: SearchDataset
      requestBody:
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/GenericDataset"
      responses:
        "200":
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/GenericDataset"
  /m/default_search/search/datasets/{id}:
    get:
      x-terraform-read: SearchDataset
      parameters:
        - name: id
          in: path
          required: true
          schema:
            type: string
      responses:
        "200":
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/GenericDataset"
components:
  schemas:
    GenericDataset:
      type: object
      required:
        - id
        - provider
        - type
      properties:
        id:
          type: string
        description:
          type: string
        provider:
          type: string
          x-terraform-name: provider_id
        type:
          type: string
      oneOf:
        - $ref: "#/components/schemas/ApiHttpDataset"
    ApiHttpDataset:
      x-terraform-name: apihttp_dataset
      allOf:
        - $ref: "#/components/schemas/GenericDatasetBase"
        - type: object
          required:
            - enabledEndpoints
          properties:
            type:
              $ref: "#/components/schemas/ApiHttpDatasetType"
            enabledEndpoints:
              type: array
              items:
                type: string
            engine:
              type: string
              x-terraform-default-value: lake
            cacheConnectionInfo:
              type: object
              properties:
                cacheRef:
                  type: string
            metadata:
              type: object
              properties:
                earliest:
                  type: string
                latestRunInfo:
                  type: object
                  properties:
                    objectCount:
                      type: integer
    GenericDatasetBase:
      type: object
      required:
        - id
        - provider
        - type
      properties:
        id:
          type: string
        description:
          type: string
        provider:
          type: string
          x-terraform-name: provider_id
        type:
          type: string
    ApiHttpDatasetType:
      type: string
      enum:
        - api_http
`))
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}

	searchDataset := resourceByName(t, resources, "SearchDataset")
	id := fieldByTFName(t, searchDataset.Fields, "id")
	if id.Required || id.Optional || !id.Computed || !id.PathParam || id.UseStateForUnknown {
		t.Fatalf("search dataset id flags = required:%v optional:%v computed:%v path:%v use_state:%v", id.Required, id.Optional, id.Computed, id.PathParam, id.UseStateForUnknown)
	}
	providerID := fieldByTFName(t, searchDataset.Fields, "provider_id")
	if providerID.Required || providerID.Optional || !providerID.Computed || providerID.UseStateForUnknown {
		t.Fatalf("search dataset provider_id flags = required:%v optional:%v computed:%v use_state:%v", providerID.Required, providerID.Optional, providerID.Computed, providerID.UseStateForUnknown)
	}
	variant := variantByName(t, searchDataset.OneOfVariants, "ApiHttpDataset")
	if variant.TerraformName != "apihttp_dataset" {
		t.Fatalf("variant TerraformName = %q", variant.TerraformName)
	}
	if variant.DiscriminatorValue != "api_http" {
		t.Fatalf("variant DiscriminatorValue = %q", variant.DiscriminatorValue)
	}
	enabledEndpoints := fieldByTFName(t, variant.Fields, "enabled_endpoints")
	if enabledEndpoints.Required || !enabledEndpoints.Optional || !enabledEndpoints.Computed {
		t.Fatalf("variant enabled_endpoints flags = required:%v optional:%v computed:%v", enabledEndpoints.Required, enabledEndpoints.Optional, enabledEndpoints.Computed)
	}

	// Computed attributes keep their prior value in the plan instead of being
	// rewritten to unknown whenever the plan carries any change (issue #246).
	if !enabledEndpoints.UseStateForUnknown {
		t.Error("variant enabled_endpoints should use state for unknown")
	}
	metadata := fieldByTFName(t, variant.Fields, "metadata")
	if !metadata.UseStateForUnknown {
		t.Error("variant metadata should use state for unknown")
	}
	if earliest := fieldByTFName(t, metadata.Fields, "earliest"); !earliest.UseStateForUnknown {
		t.Error("metadata.earliest should use state for unknown")
	}
	// The hoisted attributes mirror block values the user can edit, so their
	// prior value is not what the next apply returns.
	for _, name := range []string{"id", "description", "provider_id", "type"} {
		if field := fieldByTFName(t, searchDataset.Fields, name); field.UseStateForUnknown {
			t.Errorf("hoisted %s should not use state for unknown", name)
		}
	}
	// A rendered default already exempts the attribute from unknown marking.
	if engine := fieldByTFName(t, variant.Fields, "engine"); engine.UseStateForUnknown {
		t.Error("defaulted engine should not use state for unknown")
	}
	// Both of these can appear during the very apply that changes the Dataset.
	cacheConnectionInfo := fieldByTFName(t, variant.Fields, "cache_connection_info")
	if cacheConnectionInfo.UseStateForUnknown {
		t.Error("cache_connection_info should not use state for unknown")
	}
	if cacheRef := fieldByTFName(t, cacheConnectionInfo.Fields, "cache_ref"); cacheRef.UseStateForUnknown {
		t.Error("cache_connection_info.cache_ref should not use state for unknown")
	}
	latestRunInfo := fieldByTFName(t, metadata.Fields, "latest_run_info")
	if latestRunInfo.UseStateForUnknown {
		t.Error("metadata.latest_run_info should not use state for unknown")
	}
	if count := fieldByTFName(t, latestRunInfo.Fields, "object_count"); count.UseStateForUnknown {
		t.Error("metadata.latest_run_info.object_count should not use state for unknown")
	}
}

func TestParseKeyQueryID(t *testing.T) {
	resources, err := ParseFile(filepath.Join("..", "testdata", "fixture.yml"))
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}

	key := resourceByName(t, resources, "Key")
	if key.TypeName != "criblio_key" {
		t.Fatalf("key TypeName = %q", key.TypeName)
	}
	if len(key.Create.QueryParams) != 1 || key.Create.QueryParams[0].TerraformName != "id" {
		t.Fatalf("key query params = %#v", key.Create.QueryParams)
	}
	id := fieldByTFName(t, key.Fields, "id")
	if id.APIName != "keyId" || !id.Required || !id.ForceNew || !id.PathParam || !id.QueryParam || !id.SuppressDiff || !id.PreferState {
		t.Fatalf("key id = api:%q required:%v forceNew:%v path:%v query:%v suppress:%v prefer:%v", id.APIName, id.Required, id.ForceNew, id.PathParam, id.QueryParam, id.SuppressDiff, id.PreferState)
	}
	keyID := fieldByTFName(t, key.Fields, "key_id")
	if keyID.APIName != "terraformKeyId" || !keyID.Computed {
		t.Fatalf("key_id = api:%q computed:%v", keyID.APIName, keyID.Computed)
	}
	algorithm := fieldByTFName(t, key.Fields, "algorithm")
	if !algorithm.Optional || !algorithm.Computed || algorithm.Required {
		t.Fatalf("algorithm flags = required:%v optional:%v computed:%v", algorithm.Required, algorithm.Optional, algorithm.Computed)
	}
	if hasField(key.Fields, "plain_key") || hasField(key.Fields, "cipher_key") {
		t.Fatalf("key material fields should be ignored")
	}
}

func TestParseManagementWorkspace(t *testing.T) {
	resources, err := Parse([]byte(`
openapi: 3.1.0
paths:
  /v1/organizations/{organizationId}/workspaces:
    post:
      x-terraform-resource: true
      x-terraform-resource-name: Workspace
      parameters:
        - name: organizationId
          in: path
          required: true
          schema:
            type: string
      requestBody:
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/WorkspaceCreateRequestDTO"
      responses:
        "201":
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/WorkspaceSchema"
    get:
      x-terraform-list: Workspace
      x-terraform-list-name: Workspaces
      parameters:
        - name: organizationId
          in: path
          required: true
          schema:
            type: string
      responses:
        "200":
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/WorkspacesListResponseDTO"
  /v1/organizations/{organizationId}/workspaces/{workspaceId}:
    get:
      x-terraform-read: Workspace
      parameters:
        - name: organizationId
          in: path
          required: true
          schema:
            type: string
        - name: workspaceId
          in: path
          required: true
          schema:
            type: string
      responses:
        "200":
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/WorkspaceSchema"
    patch:
      x-terraform-update: Workspace
      x-terraform-read-after-write: true
      parameters:
        - name: organizationId
          in: path
          required: true
          schema:
            type: string
        - name: workspaceId
          in: path
          required: true
          schema:
            type: string
      requestBody:
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/WorkspacePatchRequestDTO"
      responses:
        "204":
          description: no body
components:
  schemas:
    WorkspaceCreateRequestDTO:
      type: object
      required: [workspaceId]
      properties:
        workspaceId:
          type: string
          x-terraform-name: workspace_id
        alias:
          type: string
        tags:
          type: array
          items:
            type: string
    WorkspacePatchRequestDTO:
      type: object
      properties:
        alias:
          type: string
        tags:
          type: array
          items:
            type: string
    WorkspaceSchema:
      type: object
      required: [workspaceId, region, state]
      properties:
        workspaceId:
          type: string
          x-terraform-name: workspace_id
        alias:
          type: string
        tags:
          type: array
          items:
            type: string
        region:
          type: string
        state:
          type: string
    WorkspacesListResponseDTO:
      type: object
      properties:
        items:
          type: array
          items:
            $ref: "#/components/schemas/WorkspaceSchema"
`))
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}

	workspace := resourceByName(t, resources, "Workspace")
	if workspace.Create.ResponseSchema != "WorkspaceSchema" {
		t.Fatalf("create response schema = %q", workspace.Create.ResponseSchema)
	}
	if !workspace.Update.ReadAfterWrite {
		t.Fatalf("workspace update should read after write")
	}
	if workspace.ListName != "Workspaces" || workspace.ListFileStem != "workspaces" || workspace.ListStructName != "Workspaces" {
		t.Fatalf("list metadata = %q/%q/%q", workspace.ListName, workspace.ListFileStem, workspace.ListStructName)
	}
	if len(workspace.List.PathParams) != 1 || workspace.List.PathParams[0].TerraformName != "organization_id" {
		t.Fatalf("list path params = %#v", workspace.List.PathParams)
	}

	workspaceID := fieldByTFName(t, workspace.Fields, "workspace_id")
	if !workspaceID.Required || !workspaceID.PathParam {
		t.Fatalf("workspace_id required/path = %v/%v", workspaceID.Required, workspaceID.PathParam)
	}
	alias := fieldByTFName(t, workspace.Fields, "alias")
	if !alias.RequestField || !alias.UpdateField {
		t.Fatalf("alias request/update = %v/%v", alias.RequestField, alias.UpdateField)
	}
	region := fieldByTFName(t, workspace.Fields, "region")
	if !region.Computed || region.RequestField || region.UpdateField {
		t.Fatalf("region computed/request/update = %v/%v/%v", region.Computed, region.RequestField, region.UpdateField)
	}
}

func TestParseNestedRefsAndObjectOneOf(t *testing.T) {
	resources, err := Parse([]byte(`
openapi: 3.0.0
info:
  title: test
  version: test
paths:
  /m/{groupId}/settings:
    patch:
      x-terraform-resource: true
      x-terraform-resource-name: GroupSystemSettings
      parameters:
        - name: groupId
          in: path
          required: true
          schema:
            type: string
      requestBody:
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/Settings"
      responses:
        "200":
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/Settings"
components:
  schemas:
    Settings:
      type: object
      required: [api, backups]
      properties:
        api:
          $ref: "#/components/schemas/API"
        backups:
          $ref: "#/components/schemas/Backups"
        packages:
          type: array
          items:
            $ref: "#/components/schemas/Package"
    API:
      type: object
      properties:
        host:
          type: string
    Backups:
      oneOf:
        - type: object
          properties:
            directory:
              type: string
        - type: object
          properties: {}
    Package:
      allOf:
        - type: object
          properties:
            url:
              type: string
`))
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}

	settings := resourceByName(t, resources, "GroupSystemSettings")
	api := fieldByTFName(t, settings.Fields, "api")
	if api.Type != "object" || api.NestedModelName != "GroupSystemSettingsAPIFieldModel" {
		t.Fatalf("api type/nested = %q/%q", api.Type, api.NestedModelName)
	}
	if fieldByTFName(t, api.Fields, "host").Type != "string" {
		t.Fatalf("api.host should be string")
	}

	backups := fieldByTFName(t, settings.Fields, "backups")
	if backups.Type != "object" || fieldByTFName(t, backups.Fields, "directory").Type != "string" {
		t.Fatalf("backups should resolve oneOf object fields")
	}

	packages := fieldByTFName(t, settings.Fields, "packages")
	if packages.Type != "array" || packages.ElementType != "object" || fieldByTFName(t, packages.Fields, "url").Type != "string" {
		t.Fatalf("packages should resolve array item allOf object fields, got type=%q elem=%q fields=%#v", packages.Type, packages.ElementType, packages.Fields)
	}
}

func resourceByName(t *testing.T, resources []ResourceDef, name string) ResourceDef {
	t.Helper()
	for _, resource := range resources {
		if resource.Name == name {
			return resource
		}
	}
	t.Fatalf("resource %q not found", name)
	return ResourceDef{}
}

func fieldByTFName(t *testing.T, fields []FieldDef, name string) FieldDef {
	t.Helper()
	for _, field := range fields {
		if field.TerraformName == name {
			return field
		}
	}
	t.Fatalf("field %q not found", name)
	return FieldDef{}
}

func variantByName(t *testing.T, variants []OneOfVariantDef, name string) OneOfVariantDef {
	t.Helper()
	for _, variant := range variants {
		if variant.APIName == name {
			return variant
		}
	}
	t.Fatalf("variant %q not found", name)
	return OneOfVariantDef{}
}

func hasField(fields []FieldDef, name string) bool {
	for _, field := range fields {
		if field.TerraformName == name {
			return true
		}
	}
	return false
}

func TestObjectSchemaFlattensConditionalFieldsWhenEnabled(t *testing.T) {
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(`x-terraform-flatten-object-unions: true
properties:
  type: {type: string}
allOf:
  - oneOf:
      - properties:
          interval: {type: number}
        required: [interval]
      - properties:
          multiplier: {type: number}
        required: [multiplier]
`), &document); err != nil {
		t.Fatal(err)
	}
	schema, ok, err := objectSchema(document.Content[0], &yaml.Node{Kind: yaml.MappingNode})
	if err != nil || !ok {
		t.Fatalf("objectSchema: ok=%v err=%v", ok, err)
	}
	properties, _ := mappingValue(schema, "properties")
	for _, name := range []string{"type", "interval", "multiplier"} {
		if _, ok := mappingValue(properties, name); !ok {
			t.Errorf("missing %s", name)
		}
	}
	if _, ok := mappingValue(schema, "required"); ok {
		t.Fatal("conditional fields became unconditionally required")
	}
	// Existing resource schemas keep their established union representation until
	// their migration deliberately enables complete inline-object normalization.
	document.Content[0].Content = document.Content[0].Content[2:]
	prior, ok, err := objectSchema(document.Content[0], &yaml.Node{Kind: yaml.MappingNode})
	if err != nil || !ok {
		t.Fatalf("legacy objectSchema: ok=%v err=%v", ok, err)
	}
	properties, _ = mappingValue(prior, "properties")
	if _, ok := mappingValue(properties, "interval"); ok {
		t.Fatal("unannotated schema behavior changed")
	}
}

func TestScalarMapUnionVariant(t *testing.T) {
	var union, schemas yaml.Node
	if err := yaml.Unmarshal([]byte("oneOf:\n  - $ref: '#/components/schemas/Metadata'\n"), &union); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal([]byte("Metadata:\n  type: object\n  additionalProperties: {type: string}\n"), &schemas); err != nil {
		t.Fatal(err)
	}
	variants, err := parseOneOfVariants("Monitor", union.Content[0], schemas.Content[0], "metadata")
	if err != nil {
		t.Fatal(err)
	}
	if len(variants) != 1 || variants[0].MapElementType != "string" {
		t.Fatalf("metadata union: %#v", variants)
	}
}

func TestFieldDefFlattensAnnotatedArrayItemObjectUnions(t *testing.T) {
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(`type: array
items:
  type: object
  x-terraform-flatten-object-unions: true
  oneOf:
    - required: [token]
    - $ref: '#/components/schemas/SecretConstraint'
  properties:
    authType:
      type: string
    token:
      type: string
      x-terraform-sensitive: true
    tokenSecret:
      type: string
    description:
      type: string
    metadata:
      type: array
      items:
        type: object
        properties:
          name: {type: string}
          value: {type: string}
`), &document); err != nil {
		t.Fatal(err)
	}
	var schemas yaml.Node
	if err := yaml.Unmarshal([]byte(`SecretConstraint:
  type: object
  required: [authType, tokenSecret]
  properties:
    authType: {type: string}
    tokenSecret: {type: string}
`), &schemas); err != nil {
		t.Fatal(err)
	}
	field, err := fieldDef("InputHttpRaw", "authTokensExt", document.Content[0], schemas.Content[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(field.Fields) != 5 {
		t.Fatalf("extended-token fields = %d, want 5", len(field.Fields))
	}
	for _, name := range []string{"auth_type", "token", "token_secret", "description", "metadata"} {
		child := fieldByTFName(t, field.Fields, name)
		if child.Required || !child.Optional {
			t.Errorf("conditional field %s became required", name)
		}
	}
	if !fieldByTFName(t, field.Fields, "token").Sensitive {
		t.Error("token lost sensitivity")
	}
}

// The Lakehouse Dataset's "earliest is required when enable_acceleration is
// true" rule is dropped, because the resource rejects enable_acceleration = true
// for that type with its own error. Other Dataset types keep the rule.
func TestDropLakehouseAccelerationRequirements(t *testing.T) {
	rule := []BooleanRequirement{{Property: "enable_acceleration", Value: true, Required: []string{"earliest"}}}
	variants := []OneOfVariantDef{
		{TerraformName: "cribl_search_dataset", Fields: []FieldDef{{TerraformName: "metadata", BooleanRequirements: rule}}},
		{TerraformName: "s3_dataset", Fields: []FieldDef{{TerraformName: "metadata", BooleanRequirements: rule}}},
	}
	dropLakehouseAccelerationRequirements(variants)
	if got := variants[0].Fields[0].BooleanRequirements; got != nil {
		t.Errorf("cribl_search_dataset metadata requirements = %v, want none", got)
	}
	if got := variants[1].Fields[0].BooleanRequirements; len(got) != 1 {
		t.Errorf("s3_dataset metadata requirements = %v, want the earliest rule", got)
	}
}
