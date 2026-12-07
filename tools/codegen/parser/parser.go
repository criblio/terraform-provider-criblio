package parser

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/criblio/terraform-provider-criblio/tools/specschema"
	"github.com/pb33f/libopenapi"
	"go.yaml.in/yaml/v3"
)

var httpMethods = map[string]bool{
	"get":     true,
	"put":     true,
	"post":    true,
	"delete":  true,
	"options": true,
	"head":    true,
	"patch":   true,
	"trace":   true,
}

// ParseFile reads an OpenAPI document and returns annotated Terraform resources.
func ParseFile(filename string) ([]ResourceDef, error) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("read spec: %v", err)
	}
	return Parse(content)
}

// Parse reads an OpenAPI document and returns annotated Terraform resources.
func Parse(content []byte) ([]ResourceDef, error) {
	if _, err := libopenapi.NewDocument(content); err != nil {
		return nil, fmt.Errorf("parse OpenAPI document: %v", err)
	}

	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return nil, fmt.Errorf("parse OpenAPI YAML: %v", err)
	}

	doc := documentMapping(&root)
	schemas, ok := lookupSchemas(doc)
	if !ok {
		return nil, fmt.Errorf("components.schemas mapping not found")
	}
	paths, ok := mappingValue(doc, "paths")
	if !ok || paths.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("paths mapping not found")
	}
	examples, _ := lookupExamples(doc)

	resources := map[string]*ResourceDef{}
	for index := 0; index < len(paths.Content); index += 2 {
		path := paths.Content[index].Value
		pathItem := paths.Content[index+1]
		if pathItem.Kind != yaml.MappingNode {
			continue
		}
		if err := collectOperations(resources, schemas, examples, path, pathItem); err != nil {
			return nil, err
		}
	}

	names := make([]string, 0, len(resources))
	for name := range resources {
		names = append(names, name)
	}
	sort.Strings(names)

	defs := make([]ResourceDef, 0, len(names))
	for _, name := range names {
		resource := resources[name]
		if resource.SchemaName == "" {
			resource.SchemaName = resource.Create.RequestSchema
			if resource.SchemaName == "" {
				// A bodyless create can return the durable resource directly.
				resource.SchemaName = resource.Create.ResponseSchema
			}
		}
		if err := populateFields(resource, schemas); err != nil {
			return nil, err
		}
		for _, operation := range []OperationDef{resource.Create, resource.Read, resource.Update, resource.Delete, resource.List} {
			if err := validatePathParams(operation); err != nil {
				return nil, err
			}
		}
		defs = append(defs, *resource)
	}
	return defs, nil
}

func validatePathParams(operation OperationDef) error {
	path := operation.Path
	for _, parameter := range operation.PathParams {
		path = strings.ReplaceAll(path, "{"+parameter.APIName+"}", "")
	}
	if strings.ContainsAny(path, "{}") {
		return fmt.Errorf("%s %s has an unresolved path placeholder; declare every placeholder as a path parameter", operation.Method, operation.Path)
	}
	return nil
}

func collectOperations(resources map[string]*ResourceDef, schemas, examples *yaml.Node, path string, pathItem *yaml.Node) error {
	for index := 0; index < len(pathItem.Content); index += 2 {
		method := pathItem.Content[index].Value
		if !httpMethods[method] {
			continue
		}
		operation := pathItem.Content[index+1]
		if operation.Kind != yaml.MappingNode {
			continue
		}

		if boolAnnotation(operation, "x-terraform-resource") {
			name, ok := stringAnnotation(operation, "x-terraform-resource-name")
			if !ok || name == "" {
				return fmt.Errorf("%s %s missing x-terraform-resource-name", strings.ToUpper(method), path)
			}
			resource := ensureResource(resources, name)
			resource.Create = operationDef(method, path, operation, examples)
			resource.SchemaName = resource.Create.RequestSchema
			resource.Action = boolAnnotation(operation, "x-terraform-action")
			resource.ActionResponse = boolAnnotation(operation, "x-terraform-action-response")
			resource.NoRead = boolAnnotation(operation, "x-terraform-no-read")
			resource.CreateDisabledMessage = scalarValue(operation, "x-terraform-create-disabled-message")
			resource.ValidateRequiredUnions = boolAnnotation(operation, "x-terraform-validate-required-unions")
			resource.GenerateDataSourceDocs = boolAnnotation(operation, "x-terraform-generate-data-source-docs")
			resource.PartialObjectUpdates = boolAnnotation(operation, "x-terraform-partial-object-updates")
			resource.RefreshFromAPI = boolAnnotation(operation, "x-terraform-refresh-from-api")
			resource.ResourceFactoryHook = scalarValue(operation, "x-terraform-resource-factory-hook")
			resource.DataSourceFactoryHook = scalarValue(operation, "x-terraform-data-source-factory-hook")
			resource.ClientStub = boolAnnotation(operation, "x-terraform-client-stub")
		}
		if name, ok := stringAnnotation(operation, "x-terraform-list"); ok && name != "" {
			resource := ensureResource(resources, name)
			resource.GenerateDataSourceDocs = resource.GenerateDataSourceDocs || boolAnnotation(operation, "x-terraform-generate-data-source-docs")
			resource.List = operationDef(method, path, operation, examples)
			listName, ok := stringAnnotation(operation, "x-terraform-list-name")
			if !ok || listName == "" {
				listName = name + "s"
			}
			resource.ListName = listName
			resource.ListFileStem = snake(listName)
			resource.ListStructName = exportName(listName)
			resource.ListTypeName = "criblio_" + snake(listName)
		}

		for _, annotation := range []struct {
			key string
			set func(*ResourceDef, OperationDef)
		}{
			{"x-terraform-read", func(r *ResourceDef, op OperationDef) { r.Read = op }},
			{"x-terraform-update", func(r *ResourceDef, op OperationDef) { r.Update = op }},
			{"x-terraform-delete", func(r *ResourceDef, op OperationDef) { r.Delete = op }},
		} {
			name, ok := stringAnnotation(operation, annotation.key)
			if !ok || name == "" {
				continue
			}
			resource := ensureResource(resources, name)
			annotation.set(resource, operationDef(method, path, operation, examples))
		}
	}
	return nil
}

func ensureResource(resources map[string]*ResourceDef, name string) *ResourceDef {
	resource, ok := resources[name]
	if ok {
		return resource
	}
	resource = &ResourceDef{
		Name:       name,
		FileStem:   snake(name),
		TypeName:   "criblio_" + snake(name),
		StructName: exportName(name),
	}
	resources[name] = resource
	return resource
}

func operationDef(method, path string, operation, examples *yaml.Node) OperationDef {
	paginated := false
	if parameters, ok := mappingValue(operation, "parameters"); ok {
		for _, parameter := range parameters.Content {
			if scalarValue(parameter, "in") == "query" && scalarValue(parameter, "name") == "offset" {
				paginated = true
			}
		}
	}
	return OperationDef{
		Paginated:         paginated && !boolAnnotation(operation, "x-terraform-disable-pagination"),
		DisablePagination: boolAnnotation(operation, "x-terraform-disable-pagination"),
		Method:            strings.ToUpper(method),
		Path:              path,
		OperationID:       scalarValue(operation, "operationId"),
		RequestSchema:     schemaRefName(requestSchema(operation)),
		ResponseSchema:    schemaRefName(responseSchema(operation)),
		ResponseItem:      boolAnnotation(operation, "x-terraform-response-item"),
		PathParams:        pathParams(operation),
		QueryParams:       queryParams(operation),
		Examples:          requestExamples(operation, examples),
		ReadAfterWrite:    boolAnnotation(operation, "x-terraform-read-after-write"),
		PreserveInputsAfterWrite: boolAnnotation(
			operation,
			"x-terraform-preserve-inputs-after-write",
		),
		ResetBody:  resetBody(operation),
		CreateHook: scalarValue(operation, "x-terraform-create-hook"),
		DeleteHook: scalarValue(operation, "x-terraform-delete-hook"),
	}
}

func populateFields(resource *ResourceDef, schemas *yaml.Node) error {
	if response, ok := mappingValue(schemas, resource.List.ResponseSchema); ok && !resource.List.DisablePagination {
		properties, _ := mappingValue(response, "properties")
		if _, ok := mappingValue(properties, "totalCount"); ok {
			resource.List.Paginated = true
		}
	}
	schemaName := resource.SchemaName
	if schemaName == "" && resource.List.ResponseSchema != "" {
		schemaName = listItemSchemaName(schemas, resource.List.ResponseSchema)
		resource.SchemaName = schemaName
	}
	schema, ok := mappingValue(schemas, schemaName)
	if !ok {
		return fmt.Errorf("resource %q schema %q not found", resource.Name, schemaName)
	}

	postFields, err := resolvedSchemaPropertySet(schema, schemas)
	if err != nil {
		return err
	}
	updateFields := map[string]bool{}
	if resource.Update.RequestSchema != "" {
		if updateSchema, ok := mappingValue(schemas, resource.Update.RequestSchema); ok {
			updateFields, err = resolvedSchemaPropertySet(updateSchema, schemas)
			if err != nil {
				return err
			}
		}
	}
	getFields := map[string]bool{}
	readSchemaName := resource.Read.ResponseSchema
	if resource.Read.ResponseItem {
		if response, ok := mappingValue(schemas, readSchemaName); ok {
			readSchemaName = listItemSchemaRefName(response)
		}
	}
	if readSchemaName != "" {
		if readSchema, ok := mappingValue(schemas, readSchemaName); ok {
			getFields, err = resolvedSchemaPropertySet(readSchema, schemas)
			if err != nil {
				return err
			}
		}
	}

	fields, variants, err := parseSchemaFields(resource.StructName, schema, schemas, postFields, updateFields, getFields)
	if err != nil {
		return err
	}
	if readSchemaName != "" && readSchemaName != resource.SchemaName {
		if readSchema, ok := mappingValue(schemas, readSchemaName); ok {
			readFields, readVariants, err := parseSchemaFields(resource.StructName, readSchema, schemas, postFields, updateFields, getFields)
			if err != nil {
				return err
			}
			existing := map[string]bool{}
			for _, field := range fields {
				existing[field.APIName] = true
			}
			for _, field := range readFields {
				if existing[field.APIName] {
					continue
				}
				field.Computed = true
				field.Required = false
				field.Optional = false
				fields = append(fields, field)
			}
			variants = appendMissingOneOfVariants(variants, readVariants)
		}
	}
	fields = appendPathParams(fields, resource.Create.PathParams)
	fields = appendPathParams(fields, resource.Read.PathParams)
	fields = appendPathParams(fields, resource.Update.PathParams)
	fields = appendPathParams(fields, resource.Delete.PathParams)
	fields = appendQueryParams(fields, resource.Create.QueryParams)
	qualifyNestedVariantCollisions(variants)
	sort.SliceStable(fields, func(i, j int) bool {
		return fields[i].TerraformName < fields[j].TerraformName
	})
	resource.Fields = fields
	resource.OneOfVariants = variants
	applyResourceCompatibility(resource)
	if resource.PartialObjectUpdates {
		makePartialObjectFields(resource.Fields)
	}
	return nil
}

// makePartialObjectFields allows the provider to merge selected object fields.
// Array elements remain complete replacements and retain their required fields.
func makePartialObjectFields(fields []FieldDef) {
	for index := range fields {
		field := &fields[index]
		if field.RequestField && !field.Computed && !field.PathParam && !field.QueryParam {
			field.Required = false
			field.Optional = true
		}
		if field.Type == "object" {
			makePartialObjectFields(field.Fields)
		}
	}
}

func appendMissingOneOfVariants(existing, additional []OneOfVariantDef) []OneOfVariantDef {
	seen := make(map[string]bool, len(existing))
	for _, variant := range existing {
		seen[variant.NestUnder+"\x00"+variant.SchemaName] = true
	}
	for _, variant := range additional {
		key := variant.NestUnder + "\x00" + variant.SchemaName
		if seen[key] {
			continue
		}
		seen[key] = true
		existing = append(existing, variant)
	}
	return existing
}

func listItemSchemaName(schemas *yaml.Node, responseSchemaName string) string {
	schema, ok := mappingValue(schemas, responseSchemaName)
	if !ok {
		return ""
	}
	if name := listItemSchemaRefName(schema); name != "" {
		return name
	}
	return responseSchemaName
}

func listItemSchemaRefName(schema *yaml.Node) string {
	if schema == nil {
		return ""
	}
	if properties, ok := mappingValue(schema, "properties"); ok && properties.Kind == yaml.MappingNode {
		if itemsProperty, ok := mappingValue(properties, "items"); ok {
			if itemsSchema, ok := mappingValue(itemsProperty, "items"); ok {
				return schemaRefName(itemsSchema)
			}
			return schemaRefName(itemsProperty)
		}
	}
	if itemsSchema, ok := mappingValue(schema, "items"); ok {
		return schemaRefName(itemsSchema)
	}
	return ""
}

func applyResourceCompatibility(resource *ResourceDef) {
	if resource == nil {
		return
	}
	if resource.Action {
		for index := range resource.Fields {
			field := &resource.Fields[index]
			if !field.Computed || field.Optional {
				field.ForceNew = true
			}
		}
	}
	if strings.HasPrefix(resource.TypeName, "criblio_search_") {
		fields := resource.Fields[:0]
		for _, field := range resource.Fields {
			if field.PathParam && field.TerraformName == "group_id" {
				continue
			}
			fields = append(fields, field)
		}
		resource.Fields = fields
	}
	if resource.StructName == "Notification" {
		fields := resource.Fields[:0]
		for _, field := range resource.Fields {
			if field.PathParam && field.TerraformName == "group_id" {
				continue
			}
			fields = append(fields, field)
		}
		resource.Fields = fields
	}
	if resource.StructName == "NotificationTarget" {
		fields := resource.Fields[:0]
		for _, field := range resource.Fields {
			if field.PathParam && field.TerraformName == "group_id" {
				continue
			}
			if field.TerraformName == "type" {
				field.Required = false
				field.Optional = true
				field.Computed = true
			}
			fields = append(fields, field)
		}
		resource.Fields = fields
		makeFieldsOptionalComputedFromValues(resource.OneOfVariants)
	}
	if resource.StructName == "Destination" || resource.StructName == "PackDestination" {
		keepRoot := map[string]bool{
			"environment": true,
			"group_id":    true,
			"id":          true,
			"pack":        true,
			"pipeline":    true,
			"type":        true,
		}
		fields := resource.Fields[:0]
		for _, field := range resource.Fields {
			if !keepRoot[field.TerraformName] {
				continue
			}
			if field.TerraformName == "environment" || field.TerraformName == "pipeline" || field.TerraformName == "type" {
				field.Required = false
				field.Optional = false
				field.Computed = true
			}
			fields = append(fields, field)
		}
		resource.Fields = fields
		for index := range resource.OneOfVariants {
			makeFieldsOptionalComputed(resource.OneOfVariants[index].Fields)
			preserveDestinationCredentialState(resource.OneOfVariants[index].Fields)
		}
	}
	if resource.StructName == "Source" || resource.StructName == "PackSource" {
		keepRoot := map[string]bool{
			"group_id": true,
			"id":       true,
			"pack":     true,
		}
		fields := resource.Fields[:0]
		for _, field := range resource.Fields {
			if keepRoot[field.TerraformName] {
				fields = append(fields, field)
			}
		}
		resource.Fields = fields
	}
	makeDirectDiscriminatorsOptionalComputed(resource.OneOfVariants)
	if resource.StructName == "Collector" || resource.StructName == "PackCollector" {
		makeCollectorVariantsOptionalComputed(resource.OneOfVariants)
	}
	if resource.StructName == "SearchDataset" {
		makeSearchDatasetHoistedFieldsComputed(resource.Fields)
		renameSearchDatasetProviderFields(resource.OneOfVariants)
		makeFieldsOptionalComputedFromValues(resource.OneOfVariants)
		useStateForUnknownOnSearchDatasetFields(resource)
		dropLakehouseAccelerationRequirements(resource.OneOfVariants)
	}
	if resource.StructName == "SearchDatasetProvider" {
		makeSearchDatasetProviderHoistedFieldsComputed(resource.Fields)
		makeFieldsOptionalComputedFromValues(resource.OneOfVariants)
		for index := range resource.OneOfVariants {
			preserveDestinationCredentialState(resource.OneOfVariants[index].Fields)
		}
	}
	if resource.StructName != "MappingRuleset" {
		return
	}
	for index := range resource.Fields {
		field := &resource.Fields[index]
		if field.TerraformName == "id" {
			field.Required = false
			field.Optional = true
			field.Computed = true
		}
		if field.TerraformName == "conf" {
			makeMappingRulesetFunctionDefaultsOptional(field)
		}
	}
}

func makeDirectDiscriminatorsOptionalComputed(variants []OneOfVariantDef) {
	for variantIndex := range variants {
		variant := &variants[variantIndex]
		if variant.DiscriminatorField == "" || variant.DiscriminatorValue == "" {
			continue
		}
		for fieldIndex := range variant.Fields {
			field := &variant.Fields[fieldIndex]
			if field.APIName != variant.DiscriminatorField || len(field.Enum) != 1 || field.Enum[0] != variant.DiscriminatorValue {
				continue
			}
			field.Required = false
			field.Optional = true
			field.Computed = true
			field.OptionalComputed = true
			field.ValidateEnum = true
		}
	}
}

// preserveDestinationCredentialState retains legacy API merge behavior. Sensitivity
// itself is supplied by the schema's x-terraform-sensitive annotations.
func preserveDestinationCredentialState(fields []FieldDef) {
	for index := range fields {
		field := &fields[index]
		if destinationCredentialPreservesState(*field) {
			field.PreferState = true
			field.ApplyStrategy = "stringFromAPIOrPrior"
		}
		if len(field.Fields) > 0 {
			preserveDestinationCredentialState(field.Fields)
		}
	}
}

func destinationCredentialPreservesState(field FieldDef) bool {
	if field.Type != "string" || strings.HasPrefix(field.TerraformName, "__template_") {
		return false
	}
	name := field.TerraformName
	switch {
	case name == "password", strings.HasSuffix(name, "_password"):
		return true
	case name == "token", name == "auth_token", name == "api_key":
		return true
	case name == "secret", name == "client_secret", name == "aws_secret_key", name == "account_key":
		return true
	case strings.Contains(name, "private_key") || strings.Contains(name, "passphrase"):
		return true
	default:
		return false
	}
}

func makeSearchDatasetHoistedFieldsComputed(fields []FieldDef) {
	for index := range fields {
		field := &fields[index]
		switch field.TerraformName {
		case "id", "description", "provider_id", "type":
			field.Required = false
			field.Optional = false
			field.Computed = true
		}
	}
}

// searchDatasetAPIMaterializedFields names the attributes the API can begin
// returning during the very apply that changes the Dataset: the Lakehouse cache
// connection appears once acceleration is enabled, and the acceleration run
// details appear once a scan completes. Planning those from prior state would
// promise a value the same apply then contradicts, which Terraform rejects as an
// inconsistent result, so they keep resolving at apply time.
var searchDatasetAPIMaterializedFields = map[string]bool{
	"cache_connection_info": true,
	"latest_run_info":       true,
}

// useStateForUnknownOnSearchDatasetFields keeps unconfigured computed attributes
// at their prior value in the plan.
//
// Once a plan holds any change at all, the framework rewrites every computed
// attribute whose configuration value is null to unknown, whether or not state
// holds a value, exempting only attributes that render a schema default
// (fwserver.MarkComputedNilsAsUnknown). For a Dataset that means a single real
// edit reports roughly twenty unrelated attributes as "(known after apply)" on
// every plan. The framework's own remedy is UseStateForUnknown, which copies the
// prior value, including a null one, back into the plan.
func useStateForUnknownOnSearchDatasetFields(resource *ResourceDef) {
	markSearchDatasetFieldsUseStateForUnknown(resource.Fields)
	for index := range resource.OneOfVariants {
		markSearchDatasetFieldsUseStateForUnknown(resource.OneOfVariants[index].Fields)
	}
	// The hoisted attributes mirror the selected block's values, which the user
	// can change, so their prior value is not what the next apply returns.
	// ModifyPlan projects the planned block values into them instead.
	for index := range resource.Fields {
		switch resource.Fields[index].TerraformName {
		case "id", "description", "provider_id", "type":
			resource.Fields[index].UseStateForUnknown = false
		}
	}
}

func markSearchDatasetFieldsUseStateForUnknown(fields []FieldDef) {
	for index := range fields {
		field := &fields[index]
		if searchDatasetAPIMaterializedFields[field.TerraformName] {
			continue
		}
		// A plan modifier hook replaces the generated modifier list, so the flag
		// would emit nothing while still pulling in an unused import.
		if field.PlanModifierHook != "" {
			continue
		}
		if field.Computed && !rendersStringDefault(*field) {
			field.UseStateForUnknown = true
		}
		// Recurse into single nested objects only. Prior state inside a nested
		// object list or map is addressed by element index, so copying it into a
		// new or reordered element would plan a stale value. The list or map
		// attribute itself still carries the modifier.
		if singleNestedObjectField(*field) {
			markSearchDatasetFieldsUseStateForUnknown(field.Fields)
		}
	}
}

// dropLakehouseAccelerationRequirements removes the "earliest is required when
// enable_acceleration is true" rule from the Lakehouse (cribl_search) Dataset's
// metadata. The API never accepts enable_acceleration = true for that type, and
// the resource's ValidateConfig rejects it with the reason, so the rule would
// only add a second, misleading error asking for earliest. Other Dataset types
// keep it.
func dropLakehouseAccelerationRequirements(variants []OneOfVariantDef) {
	for variantIndex := range variants {
		variant := &variants[variantIndex]
		if variant.TerraformName != "cribl_search_dataset" {
			continue
		}
		for fieldIndex := range variant.Fields {
			if variant.Fields[fieldIndex].TerraformName == "metadata" {
				variant.Fields[fieldIndex].BooleanRequirements = nil
			}
		}
	}
}

// rendersStringDefault reports whether the schema gives the field a Default,
// which already exempts it from unknown marking.
func rendersStringDefault(field FieldDef) bool {
	return field.Type == "string" && (field.FixedValue != "" || field.DefaultValue != "")
}

func singleNestedObjectField(field FieldDef) bool {
	return field.Type == "object" && field.ElementType != "object" && len(field.Fields) > 0
}

func makeSearchDatasetProviderHoistedFieldsComputed(fields []FieldDef) {
	for index := range fields {
		field := &fields[index]
		switch field.TerraformName {
		case "id", "description", "type":
			field.Required = false
			field.Optional = false
			field.Computed = true
		}
	}
}

func renameSearchDatasetProviderFields(variants []OneOfVariantDef) {
	for variantIndex := range variants {
		renameProviderField(variants[variantIndex].Fields)
	}
}

func renameProviderField(fields []FieldDef) {
	for index := range fields {
		field := &fields[index]
		if field.APIName == "provider" {
			field.TerraformName = "provider_id"
			field.GoName = "ProviderID"
		}
		renameProviderField(field.Fields)
	}
}

func makeCollectorVariantsOptionalComputed(variants []OneOfVariantDef) {
	for variantIndex := range variants {
		inputRequired := false
		for _, field := range variants[variantIndex].Fields {
			if field.TerraformName == "input" && field.Required {
				inputRequired = true
				break
			}
		}
		makeFieldsOptionalComputed(variants[variantIndex].Fields)
		if inputRequired {
			for fieldIndex := range variants[variantIndex].Fields {
				field := &variants[variantIndex].Fields[fieldIndex]
				if field.TerraformName == "input" {
					field.Required = true
					field.Optional = false
					field.Computed = false
					field.OptionalComputed = false
					break
				}
			}
		}
		addCollectorPlanModifierHooks(variants[variantIndex].Fields)
	}
}

func makeFieldsOptionalComputedFromValues(variants []OneOfVariantDef) {
	for variantIndex := range variants {
		makeFieldsOptionalComputed(variants[variantIndex].Fields)
	}
}

func makeFieldsOptionalComputed(fields []FieldDef) {
	for fieldIndex := range fields {
		field := &fields[fieldIndex]
		field.Required = false
		field.Optional = true
		field.Computed = true
		field.OptionalComputed = true
		makeFieldsOptionalComputed(field.Fields)
	}
}

func addCollectorPlanModifierHooks(fields []FieldDef) {
	for fieldIndex := range fields {
		field := &fields[fieldIndex]
		switch field.TerraformName {
		case "conf", "input", "schedule":
			if field.Type == "object" {
				field.PlanModifierHook = "collectorPreferConfigOrStatePlanModifiers"
			}
		}
		addCollectorPlanModifierHooks(field.Fields)
	}
}

func makeMappingRulesetFunctionDefaultsOptional(field *FieldDef) {
	for index := range field.Fields {
		nested := &field.Fields[index]
		if nested.TerraformName == "functions" {
			for nestedIndex := range nested.Fields {
				functionField := &nested.Fields[nestedIndex]
				if functionField.TerraformName == "id" || functionField.TerraformName == "final" {
					functionField.Required = false
					functionField.Optional = true
					functionField.Computed = false
					functionField.FixedValue = ""
				}
				if functionField.TerraformName == "conf" {
					makeMappingRulesetAddNameOptional(functionField)
				}
			}
			return
		}
	}
}

func makeMappingRulesetAddNameOptional(field *FieldDef) {
	for index := range field.Fields {
		nested := &field.Fields[index]
		if nested.TerraformName != "add" {
			continue
		}
		for nestedIndex := range nested.Fields {
			addField := &nested.Fields[nestedIndex]
			if addField.TerraformName != "name" {
				continue
			}
			addField.Required = false
			addField.Optional = true
			addField.Computed = false
			addField.FixedValue = ""
		}
	}
}

func parseSchemaFields(modelName string, schema, schemas *yaml.Node, postFields, updateFields, getFields map[string]bool) ([]FieldDef, []OneOfVariantDef, error) {
	if _, ok := mappingValue(schema, "allOf"); ok {
		resolved, ok, err := objectSchema(schema, schemas)
		if err != nil {
			return nil, nil, err
		}
		if ok {
			schema = resolved
		}
	}
	required := requiredSet(schema)
	properties, ok := mappingValue(schema, "properties")

	var fields []FieldDef
	var variants []OneOfVariantDef
	if ok && properties.Kind == yaml.MappingNode {
		for index := 0; index < len(properties.Content); index += 2 {
			apiName := properties.Content[index].Value
			property := properties.Content[index+1]
			if ignoredAPIProperty(apiName, property) {
				continue
			}

			unionSchema := property
			referencedUnion := false
			if schemaName := directSchemaRefName(property); schemaName != "" {
				if resolved, found := mappingValue(schemas, schemaName); found {
					unionSchema = resolved
					referencedUnion = true
				}
			}
			if oneOf, hasOneOf := mappingValue(unionSchema, "oneOf"); hasOneOf && oneOf.Kind == yaml.SequenceNode {
				parsed, err := parseOneOfVariants(modelName, unionSchema, schemas, apiName)
				if err != nil {
					return nil, nil, err
				}
				if len(parsed) > 0 && (!referencedUnion || len(parsed) == len(oneOf.Content)) {
					discriminatorAtParent := boolAnnotation(property, "x-terraform-discriminator-at-parent") ||
						boolAnnotation(unionSchema, "x-terraform-discriminator-at-parent")
					parentOptionalComputed := boolAnnotation(property, "x-terraform-optional-computed")
					parentComputed := parentOptionalComputed || boolAnnotation(property, "readOnly") ||
						boolAnnotation(property, "x-terraform-computed") || (getFields[apiName] && !postFields[apiName])
					for variantIndex := range parsed {
						parsed[variantIndex].ParentRequired = required[apiName]
						parsed[variantIndex].ParentComputed = parentComputed
						parsed[variantIndex].ParentOptionalComputed = parentOptionalComputed
						parsed[variantIndex].RequestField = postFields[apiName]
						parsed[variantIndex].UpdateField = updateFields[apiName]
						parsed[variantIndex].DiscriminatorAtParent = discriminatorAtParent
					}
					variants = append(variants, parsed...)
					continue
				}
			}

			field, err := fieldDef(modelName, apiName, property, schemas)
			if err != nil {
				return nil, nil, err
			}
			applyFieldAnnotations(&field, property, required[apiName], postFields[apiName], updateFields[apiName], getFields[apiName])
			fields = append(fields, field)
		}
	}
	applyDiscriminatorMappingEnum(schema, fields)
	if oneOf, ok := mappingValue(schema, "oneOf"); ok && oneOf.Kind == yaml.SequenceNode {
		parsed, err := parseOneOfVariants(modelName, schema, schemas, "")
		if err != nil {
			return nil, nil, err
		}
		variants = append(variants, parsed...)
	}
	return fields, variants, nil
}

func qualifyNestedVariantCollisions(variants []OneOfVariantDef) {
	counts := map[string]int{}
	for _, variant := range variants {
		if variant.NestUnder != "" {
			counts[variant.GoName]++
		}
	}
	for index := range variants {
		variant := &variants[index]
		if variant.NestUnder == "" || counts[variant.GoName] < 2 {
			continue
		}
		prefix := exportName(variant.NestUnder)
		variant.GoName = prefix + variant.GoName
		variant.ModelName = prefix + variant.ModelName
		variant.TerraformName = snake(variant.NestUnder) + "_" + variant.TerraformName
		qualifyNestedFieldModels(variant.Fields, prefix)
	}
}

func qualifyNestedFieldModels(fields []FieldDef, prefix string) {
	for index := range fields {
		field := &fields[index]
		if field.NestedModelName != "" {
			field.NestedModelName = prefix + field.NestedModelName
			field.NestedAPIModelName = prefix + field.NestedAPIModelName
			field.NestedAttrTypes = prefix + field.NestedAttrTypes
		}
		qualifyNestedFieldModels(field.Fields, prefix)
	}
}

func applyDiscriminatorMappingEnum(schema *yaml.Node, fields []FieldDef) {
	if !boolAnnotation(schema, "x-terraform-discriminator-mapping-validator") {
		return
	}
	discriminator, ok := mappingValue(schema, "discriminator")
	if !ok {
		return
	}
	propertyName := scalarValue(discriminator, "propertyName")
	mapping, ok := mappingValue(discriminator, "mapping")
	if propertyName == "" || !ok || mapping.Kind != yaml.MappingNode {
		return
	}

	values := make([]string, 0, len(mapping.Content)/2)
	for index := 0; index < len(mapping.Content); index += 2 {
		values = append(values, mapping.Content[index].Value)
	}
	sort.Strings(values)

	for index := range fields {
		if fields[index].APIName == propertyName && fields[index].Type == "string" {
			fields[index].Enum = values
			fields[index].ValidateEnum = true
			return
		}
	}
}

func parseOneOfVariants(parentModelName string, unionSchema, schemas *yaml.Node, nestUnder string) ([]OneOfVariantDef, error) {
	oneOf, ok := mappingValue(unionSchema, "oneOf")
	if !ok || oneOf.Kind != yaml.SequenceNode {
		return nil, nil
	}
	discriminatorField := ""
	var discriminator *yaml.Node
	if node, ok := mappingValue(unionSchema, "discriminator"); ok {
		discriminator = node
		discriminatorField = scalarValue(discriminator, "propertyName")
	}
	var variants []OneOfVariantDef
	for _, variantRef := range oneOf.Content {
		schemaName := schemaRefName(variantRef)
		if schemaName == "" {
			continue
		}
		variantSchema, ok := mappingValue(schemas, schemaName)
		if !ok {
			return nil, fmt.Errorf("oneOf schema %q not found", schemaName)
		}
		variantFields, _, err := parseSchemaFields(schemaName, variantSchema, schemas, schemaPropertySet(variantSchema), schemaPropertySet(variantSchema), schemaPropertySet(variantSchema))
		if err != nil {
			return nil, err
		}
		tfName := schemaName
		if renamed, ok := stringAnnotation(variantSchema, "x-terraform-name"); ok && renamed != "" {
			tfName = renamed
		}
		modelName := exportName(schemaName) + "Model"
		if exportName(schemaName) == exportName(parentModelName) {
			modelName = exportName(schemaName) + "VariantModel"
		}
		discriminatorValue := discriminatorValue(variantFields, discriminatorField)
		if discriminatorValue == "" && discriminator != nil {
			discriminatorValue = discriminatorMappingValue(discriminator, schemaName)
		}
		setDiscriminatorFieldEnum(variantFields, discriminatorField, discriminatorValue)
		mapElementType := ""
		if additional, ok := mappingValue(variantSchema, "additionalProperties"); ok && len(variantFields) == 0 {
			switch scalarValue(additional, "type") {
			case "string", "boolean", "integer", "number":
				mapElementType = scalarValue(additional, "type")
			}
		}
		variants = append(variants, OneOfVariantDef{
			MapElementType:     mapElementType,
			APIName:            schemaName,
			TerraformName:      snake(tfName),
			GoName:             exportName(schemaName),
			ModelName:          modelName,
			SchemaName:         schemaName,
			NestUnder:          nestUnder,
			DiscriminatorField: discriminatorField,
			DiscriminatorValue: discriminatorValue,
			Fields:             variantFields,
		})
	}
	return variants, nil
}

func applyFieldAnnotations(field *FieldDef, property *yaml.Node, required, requestField, updateField, getField bool) {
	field.RequestField = requestField
	field.RequestComputed = boolAnnotation(property, "x-terraform-request-computed")
	field.UpdateField = updateField
	field.Required = required
	field.Optional = !field.Required
	if boolAnnotation(property, "readOnly") || boolAnnotation(property, "x-terraform-computed") || (getField && !requestField) {
		field.Computed = true
		field.Required = false
		field.Optional = false
	}
	if boolAnnotation(property, "x-terraform-optional-computed") {
		field.Computed = true
		field.Required = false
		field.Optional = true
		field.OptionalComputed = true
	}
	if boolAnnotation(property, "x-terraform-computed-recursive") {
		makeFieldsComputed(field.Fields)
	}
	if boolAnnotation(property, "writeOnly") {
		field.Sensitive = true
		field.PreferState = true
		field.ApplyStrategy = "stringFromAPIOrPrior"
	}
	if boolAnnotation(property, "x-terraform-sensitive") {
		field.Sensitive = true
	}
	if boolAnnotation(property, "x-terraform-prefer-state") {
		field.PreferState = true
	}
	if suppressDiffAnnotation(property) {
		field.SuppressDiff = true
	}
	if boolAnnotation(property, "x-terraform-force-new") {
		field.ForceNew = true
	}
	if boolAnnotation(property, "x-terraform-force-new-always") {
		field.ForceNew = true
		field.StrictForceNew = true
	}
	if boolAnnotation(property, "x-terraform-local-only") {
		field.RequestField = false
		field.UpdateField = false
	}
	field.ConflictsWith = scalarValue(property, "x-terraform-conflicts-with")
	if fixedValue := fixedValueAnnotation(property); fixedValue != "" {
		field.FixedValue = fixedValue
		field.Required = false
		field.Optional = true
		field.Computed = true
	}
	if defaultValue := scalarValue(property, "x-terraform-default-value"); defaultValue != "" {
		field.DefaultValue = defaultValue
		field.Required = false
		field.Optional = true
		field.Computed = true
	}
	if field.PreferState && field.Sensitive {
		field.ApplyStrategy = "stringFromAPIOrPrior"
	} else if field.PreferState {
		field.ApplyStrategy = "preferState"
	}
}

func makeFieldsComputed(fields []FieldDef) {
	for index := range fields {
		field := &fields[index]
		field.Required = false
		field.Optional = false
		field.Computed = true
		field.OptionalComputed = false
		makeFieldsComputed(field.Fields)
	}
}

func fieldDef(modelName, apiName string, property, schemas *yaml.Node) (FieldDef, error) {
	tfName := apiName
	if renamed, ok := stringAnnotation(property, "x-terraform-name"); ok && renamed != "" {
		tfName = renamed
	}
	schemaForType := property
	if schemaName := directSchemaRefName(property); schemaName != "" {
		resolved, found := mappingValue(schemas, schemaName)
		if !found {
			return FieldDef{}, fmt.Errorf("field schema %q not found", schemaName)
		}
		schemaForType = resolved
	}
	fieldType := schemaType(schemaForType)
	if objectSchema, ok, err := objectSchemaForProperty(property, schemas); err != nil {
		return FieldDef{}, err
	} else if ok && objectSchema != nil {
		fieldType = "object"
	}
	fieldElementType := elementType(schemaForType)
	if fieldType == "array" {
		if items, ok := mappingValue(schemaForType, "items"); ok {
			if objectSchema, ok, err := objectSchemaForProperty(items, schemas); err != nil {
				return FieldDef{}, err
			} else if ok && objectSchema != nil {
				fieldElementType = "object"
			}
		}
	}
	pattern, err := patternValidator(property, schemaForType)
	if err != nil {
		return FieldDef{}, fmt.Errorf("%s.%s: %v", modelName, apiName, err)
	}
	fieldConstraintValues, err := fieldConstraints(fieldType, property, schemaForType)
	if err != nil {
		return FieldDef{}, fmt.Errorf("%s.%s: %v", modelName, apiName, err)
	}
	var elementPattern string
	var elementConstraints constraints
	if fieldType == "array" && fieldElementType == "string" {
		items, ok := mappingValue(schemaForType, "items")
		if !ok {
			return FieldDef{}, fmt.Errorf("%s.%s array field missing items schema", modelName, apiName)
		}
		resolvedItems := items
		if schemaName := directSchemaRefName(items); schemaName != "" {
			resolved, found := mappingValue(schemas, schemaName)
			if !found {
				return FieldDef{}, fmt.Errorf("array item schema %q not found", schemaName)
			}
			resolvedItems = resolved
		}
		elementPattern, err = patternValidator(items, resolvedItems)
		if err != nil {
			return FieldDef{}, fmt.Errorf("%s.%s items: %v", modelName, apiName, err)
		}
		elementConstraints, err = fieldConstraints("string", items, resolvedItems)
		if err != nil {
			return FieldDef{}, fmt.Errorf("%s.%s items: %v", modelName, apiName, err)
		}
	}
	field := FieldDef{
		APIName:       apiName,
		TerraformName: snake(tfName),
		GoName:        exportName(tfName),
		Type:          fieldType,
		ElementType:   fieldElementType,
		Description:   scalarValue(property, "description"),
		CustomType:    scalarValue(property, "x-terraform-custom-type"),
		ElementCustomType: scalarValue(
			property,
			"x-terraform-element-custom-type",
		),
		PlanModifierHook: scalarValue(property, "x-terraform-plan-modifier-hook"),
		UseStateForUnknown: boolAnnotation(
			property,
			"x-terraform-use-state-for-unknown",
		),
		ListAttribute: boolAnnotation(property, "x-terraform-list-attribute"),
		EmitEmpty:     boolAnnotation(property, "x-terraform-emit-empty"),
		FixedValue:    fixedValueAnnotation(property),
		DefaultValue:  scalarValue(property, "x-terraform-default-value"),
		ObjectAsJSON:  boolAnnotation(property, "x-terraform-object-as-json"),
		NotNull:       boolAnnotation(property, "x-terraform-not-null"),
		ValidJSON:     boolAnnotation(property, "x-terraform-valid-json"),
		ReadOnly:      boolAnnotation(property, "readOnly"),
		WriteOnly:     boolAnnotation(property, "writeOnly"),
		Enum:          enumValues(schemaForType),
		ValidateEnum: boolAnnotation(
			property,
			"x-terraform-enum-validator",
		),
		Pattern:          pattern,
		MinLength:        fieldConstraintValues.minLength,
		MaxLength:        fieldConstraintValues.maxLength,
		Minimum:          fieldConstraintValues.minimum,
		Maximum:          fieldConstraintValues.maximum,
		MinItems:         fieldConstraintValues.minItems,
		MaxItems:         fieldConstraintValues.maxItems,
		UniqueItems:      fieldConstraintValues.uniqueItems,
		ElementPattern:   elementPattern,
		ElementMinLength: elementConstraints.minLength,
		ElementMaxLength: elementConstraints.maxLength,
	}
	if field.Type == "array" && field.ElementType == "object" {
		items, ok := mappingValue(schemaForType, "items")
		if !ok {
			return FieldDef{}, fmt.Errorf("%s.%s array field missing items schema", modelName, apiName)
		}
		if schemaName := schemaRefName(items); schemaName != "" && !boolAnnotation(items, "x-terraform-flatten-object-unions") {
			var found bool
			items, found = mappingValue(schemas, schemaName)
			if !found {
				return FieldDef{}, fmt.Errorf("array item schema %q not found", schemaName)
			}
		}
		if resolved, ok, err := objectSchema(items, schemas); err != nil {
			return FieldDef{}, err
		} else if ok {
			items = resolved
		}
		fields, _, err := parseSchemaFields(modelName+exportName(tfName), items, schemas, schemaPropertySet(items), schemaPropertySet(items), schemaPropertySet(items))
		if err != nil {
			return FieldDef{}, err
		}
		field.Fields = fields
		nestedName := nestedModelPrefix(modelName, tfName)
		field.NestedModelName = nestedName + "Model"
		field.NestedAPIModelName = nestedName + "APIModel"
		field.NestedAttrTypes = nestedName + "AttrTypes"
	}
	if field.Type == "object" && !field.ObjectAsJSON && field.CustomType != "types.DynamicType{}" {
		objectSchema := schemaForType
		if resolved, ok, err := objectSchemaForProperty(property, schemas); err != nil {
			return FieldDef{}, err
		} else if ok {
			objectSchema = resolved
		}
		if additional, ok := mappingValue(objectSchema, "additionalProperties"); ok && additional.Kind == yaml.MappingNode {
			mapSchema := additional
			if resolved, ok, err := objectSchemaForProperty(additional, schemas); err != nil {
				return FieldDef{}, err
			} else if ok {
				mapSchema = resolved
			}
			if properties, ok := mappingValue(mapSchema, "properties"); ok && properties.Kind == yaml.MappingNode {
				fields, _, err := parseSchemaFields(modelName+exportName(tfName), mapSchema, schemas, schemaPropertySet(mapSchema), schemaPropertySet(mapSchema), schemaPropertySet(mapSchema))
				if err != nil {
					return FieldDef{}, err
				}
				field.ElementType = "object"
				field.Fields = fields
				nestedName := nestedModelPrefix(modelName, tfName)
				field.NestedModelName = nestedName + "Model"
				field.NestedAPIModelName = nestedName + "APIModel"
				field.NestedAttrTypes = nestedName + "AttrTypes"
				return field, nil
			}
		}
		if properties, ok := mappingValue(objectSchema, "properties"); ok && properties.Kind == yaml.MappingNode {
			fields, _, err := parseSchemaFields(modelName+exportName(tfName), objectSchema, schemas, schemaPropertySet(objectSchema), schemaPropertySet(objectSchema), schemaPropertySet(objectSchema))
			if err != nil {
				return FieldDef{}, err
			}
			field.Fields = fields
			nestedName := nestedModelPrefix(modelName, tfName)
			field.NestedModelName = nestedName + "Model"
			field.NestedAPIModelName = nestedName + "APIModel"
			field.NestedAttrTypes = nestedName + "AttrTypes"
			field.BooleanRequirements, err = booleanRequirements(objectSchema, fields)
			if err != nil {
				return FieldDef{}, fmt.Errorf("%s.%s: %w", modelName, apiName, err)
			}
		}
	}
	return field, nil
}

// Recognize a single boolean equality condition with a required trigger. More
// complex JSON Schema conditions need their own translation rather than guessing.
func booleanRequirements(schema *yaml.Node, fields []FieldDef) ([]BooleanRequirement, error) {
	condition, ok := mappingValue(schema, "if")
	if !ok || condition.Kind != yaml.MappingNode || len(condition.Content) != 4 {
		return nil, nil
	}
	properties, ok := mappingValue(condition, "properties")
	if !ok || properties.Kind != yaml.MappingNode || len(properties.Content) != 2 {
		return nil, nil
	}
	property := properties.Content[0].Value
	triggerRequired, ok := mappingValue(condition, "required")
	if !ok || triggerRequired.Kind != yaml.SequenceNode || len(triggerRequired.Content) != 1 || triggerRequired.Content[0].Value != property {
		return nil, nil
	}
	equality := properties.Content[1]
	constant, ok := mappingValue(equality, "const")
	if !ok || len(equality.Content) != 2 || constant.Tag != "!!bool" {
		return nil, nil
	}
	then, ok := mappingValue(schema, "then")
	if !ok || then.Kind != yaml.MappingNode || len(then.Content) != 2 {
		return nil, nil
	}
	required, ok := mappingValue(then, "required")
	if !ok || required.Kind != yaml.SequenceNode || len(required.Content) == 0 {
		return nil, nil
	}
	byAPIName := make(map[string]FieldDef, len(fields))
	for _, field := range fields {
		byAPIName[field.APIName] = field
	}
	trigger, ok := byAPIName[property]
	if !ok || trigger.Type != "boolean" {
		return nil, fmt.Errorf("if/then trigger %q must refer to a boolean property", property)
	}
	var conditionValue bool
	if err := constant.Decode(&conditionValue); err != nil {
		return nil, fmt.Errorf("decode boolean condition: %w", err)
	}
	rule := BooleanRequirement{Property: trigger.TerraformName, Value: conditionValue}
	for _, name := range required.Content {
		field, ok := byAPIName[name.Value]
		if !ok {
			return nil, fmt.Errorf("if/then required property %q not found", name.Value)
		}
		rule.Required = append(rule.Required, field.TerraformName)
	}
	return []BooleanRequirement{rule}, nil
}

type constraints struct {
	minLength   *int
	maxLength   *int
	minimum     string
	maximum     string
	minItems    *int
	maxItems    *int
	uniqueItems bool
}

func fieldConstraints(fieldType string, property, resolvedSchema *yaml.Node) (constraints, error) {
	var output constraints
	var err error
	switch fieldType {
	case "string":
		output.minLength, err = integerKeyword(property, resolvedSchema, "minLength")
		if err != nil {
			return constraints{}, err
		}
		output.maxLength, err = integerKeyword(property, resolvedSchema, "maxLength")
	case "integer":
		output.minimum, err = numericKeyword(property, resolvedSchema, "minimum", true)
		if err != nil {
			return constraints{}, err
		}
		output.maximum, err = numericKeyword(property, resolvedSchema, "maximum", true)
	case "number":
		output.minimum, err = numericKeyword(property, resolvedSchema, "minimum", false)
		if err != nil {
			return constraints{}, err
		}
		output.maximum, err = numericKeyword(property, resolvedSchema, "maximum", false)
	case "array":
		output.minItems, err = integerKeyword(property, resolvedSchema, "minItems")
		if err != nil {
			return constraints{}, err
		}
		output.maxItems, err = integerKeyword(property, resolvedSchema, "maxItems")
		output.uniqueItems = boolKeyword(property, resolvedSchema, "uniqueItems")
	}
	if err != nil {
		return constraints{}, err
	}
	return output, nil
}

func integerKeyword(property, resolvedSchema *yaml.Node, key string) (*int, error) {
	value, ok := constraintValue(property, resolvedSchema, key)
	if !ok {
		return nil, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 0 {
		return nil, fmt.Errorf("OpenAPI %s must be a non-negative integer, got %q", key, value)
	}
	return &parsed, nil
}

func numericKeyword(property, resolvedSchema *yaml.Node, key string, integer bool) (string, error) {
	value, ok := constraintValue(property, resolvedSchema, key)
	if !ok {
		return "", nil
	}
	if integer {
		if _, err := strconv.ParseInt(value, 10, 64); err != nil {
			return "", fmt.Errorf("OpenAPI %s must be an int64, got %q", key, value)
		}
		return value, nil
	}
	if _, err := strconv.ParseFloat(value, 64); err != nil {
		return "", fmt.Errorf("OpenAPI %s must be a float64, got %q", key, value)
	}
	return value, nil
}

func boolKeyword(property, resolvedSchema *yaml.Node, key string) bool {
	if value, ok := boolValue(property, key); ok {
		return value
	}
	if property != resolvedSchema {
		value, _ := boolValue(resolvedSchema, key)
		return value
	}
	return false
}

func constraintValue(property, resolvedSchema *yaml.Node, key string) (string, bool) {
	if value, ok := mappingValue(property, key); ok && value.Kind == yaml.ScalarNode {
		return value.Value, true
	}
	if property != resolvedSchema {
		if value, ok := mappingValue(resolvedSchema, key); ok && value.Kind == yaml.ScalarNode {
			return value.Value, true
		}
	}
	return "", false
}

func patternValidator(property, resolvedSchema *yaml.Node) (string, error) {
	if enabled, ok := boolValue(property, "x-terraform-pattern-validator"); ok && !enabled {
		return "", nil
	}
	if property != resolvedSchema {
		if enabled, ok := boolValue(resolvedSchema, "x-terraform-pattern-validator"); ok && !enabled {
			return "", nil
		}
	}

	pattern := scalarValue(property, "pattern")
	if pattern == "" && property != resolvedSchema {
		pattern = scalarValue(resolvedSchema, "pattern")
	}
	if pattern == "" {
		return "", nil
	}
	if _, err := regexp.Compile(pattern); err != nil {
		return "", fmt.Errorf("compile OpenAPI pattern %q: %v", pattern, err)
	}
	return pattern, nil
}

func ignoredAPIProperty(apiName string, property *yaml.Node) bool {
	return strings.HasPrefix(apiName, "__") || ignoredAnnotation(property)
}

func ignoredAnnotation(property *yaml.Node) bool {
	return boolAnnotation(property, "x-terraform-ignore")
}

func enumValues(property *yaml.Node) []string {
	if value := scalarValue(property, "const"); value != "" {
		return []string{value}
	}
	enum, ok := mappingValue(property, "enum")
	if !ok || enum.Kind != yaml.SequenceNode {
		return nil
	}
	values := make([]string, 0, len(enum.Content))
	for _, item := range enum.Content {
		if item.Kind == yaml.ScalarNode {
			values = append(values, item.Value)
		}
	}
	return values
}

func discriminatorValue(fields []FieldDef, discriminatorField string) string {
	if discriminatorField == "" {
		discriminatorField = "type"
	}
	for _, field := range fields {
		if field.APIName == discriminatorField && len(field.Enum) == 1 {
			return field.Enum[0]
		}
		if field.APIName != "collector" {
			continue
		}
		for _, nested := range field.Fields {
			if nested.APIName == "type" && len(nested.Enum) == 1 {
				return nested.Enum[0]
			}
		}
	}
	return ""
}

func discriminatorMappingValue(discriminator *yaml.Node, schemaName string) string {
	mapping, ok := mappingValue(discriminator, "mapping")
	if !ok || mapping.Kind != yaml.MappingNode {
		return ""
	}
	for index := 0; index < len(mapping.Content); index += 2 {
		ref := mapping.Content[index+1].Value
		if refName := ref[strings.LastIndex(ref, "/")+1:]; refName == schemaName {
			return mapping.Content[index].Value
		}
	}
	return ""
}

func setDiscriminatorFieldEnum(fields []FieldDef, discriminatorField, value string) {
	if discriminatorField == "" || value == "" {
		return
	}
	for index := range fields {
		if fields[index].APIName != discriminatorField || fields[index].Type != "string" {
			continue
		}
		fields[index].Enum = []string{value}
		return
	}
}

func nestedModelPrefix(modelName, fieldName string) string {
	prefix := modelName + exportName(fieldName)
	if prefix == modelName+"API" {
		return modelName + "APIField"
	}
	return prefix
}

func objectSchemaForProperty(property, schemas *yaml.Node) (*yaml.Node, bool, error) {
	if scalarValue(property, "type") == "array" {
		return nil, false, nil
	}
	if boolAnnotation(property, "x-terraform-flatten-object-unions") {
		return objectSchema(property, schemas)
	}
	schema := property
	if schemaName := schemaRefName(property); schemaName != "" {
		var found bool
		schema, found = mappingValue(schemas, schemaName)
		if !found {
			return nil, false, fmt.Errorf("object schema %q not found", schemaName)
		}
	}
	return objectSchema(schema, schemas)
}

func objectSchema(schema, schemas *yaml.Node) (*yaml.Node, bool, error) {
	if boolAnnotation(schema, "x-terraform-flatten-object-unions") {
		resolved, err := specschema.Flatten(schema, schemas)
		if err != nil {
			return nil, false, err
		}
		_, ok := mappingValue(resolved, "properties")
		return resolved, ok, nil
	}
	if properties, ok := mappingValue(schema, "properties"); ok && properties.Kind == yaml.MappingNode {
		return schema, true, nil
	}

	if oneOf, ok := mappingValue(schema, "oneOf"); ok && oneOf.Kind == yaml.SequenceNode {
		for _, item := range oneOf.Content {
			itemSchema := item
			if schemaName := schemaRefName(item); schemaName != "" {
				var found bool
				itemSchema, found = mappingValue(schemas, schemaName)
				if !found {
					return nil, false, fmt.Errorf("oneOf schema %q not found", schemaName)
				}
			}
			resolved, ok, err := objectSchema(itemSchema, schemas)
			if err != nil {
				return nil, false, err
			}
			if ok {
				return resolved, true, nil
			}
		}
		return nil, false, nil
	}

	allOf, ok := mappingValue(schema, "allOf")
	if !ok || allOf.Kind != yaml.SequenceNode {
		return nil, false, nil
	}

	properties := &yaml.Node{Kind: yaml.MappingNode}
	required := &yaml.Node{Kind: yaml.SequenceNode}
	seenRequired := map[string]bool{}
	for _, item := range allOf.Content {
		itemSchema := item
		if schemaName := schemaRefName(item); schemaName != "" {
			var found bool
			itemSchema, found = mappingValue(schemas, schemaName)
			if !found {
				return nil, false, fmt.Errorf("allOf schema %q not found", schemaName)
			}
		}
		resolved, ok, err := objectSchema(itemSchema, schemas)
		if err != nil {
			return nil, false, err
		}
		if !ok {
			continue
		}
		if itemProperties, ok := mappingValue(resolved, "properties"); ok && itemProperties.Kind == yaml.MappingNode {
			for index := 0; index < len(itemProperties.Content); index += 2 {
				setOrAppendMappingValue(properties, itemProperties.Content[index], itemProperties.Content[index+1])
			}
		}
		if itemRequired, ok := mappingValue(resolved, "required"); ok && itemRequired.Kind == yaml.SequenceNode {
			for _, name := range itemRequired.Content {
				if seenRequired[name.Value] {
					continue
				}
				seenRequired[name.Value] = true
				required.Content = append(required.Content, name)
			}
		}
	}
	if len(properties.Content) == 0 {
		return nil, false, nil
	}

	merged := &yaml.Node{Kind: yaml.MappingNode}
	merged.Content = append(merged.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "type"}, &yaml.Node{Kind: yaml.ScalarNode, Value: "object"})
	merged.Content = append(merged.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "properties"}, properties)
	if len(required.Content) > 0 {
		merged.Content = append(merged.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "required"}, required)
	}
	return merged, true, nil
}

func setOrAppendMappingValue(node, key, value *yaml.Node) {
	for index := 0; index < len(node.Content); index += 2 {
		if node.Content[index].Value == key.Value {
			node.Content[index+1] = value
			return
		}
	}
	node.Content = append(node.Content, key, value)
}

func appendPathParams(fields []FieldDef, params []FieldDef) []FieldDef {
	existing := map[string]bool{}
	for _, field := range fields {
		existing[field.TerraformName] = true
	}
	for _, param := range params {
		if existing[param.TerraformName] {
			for index := range fields {
				if fields[index].TerraformName == param.TerraformName {
					if fields[index].FixedValue == "" && fields[index].DefaultValue == "" {
						fields[index].Required = true
						fields[index].Optional = false
						fields[index].Computed = false
					} else {
						fields[index].Required = false
						fields[index].Optional = true
						fields[index].Computed = true
					}
					fields[index].ForceNew = true
					fields[index].PathParam = true
				}
			}
			continue
		}
		fields = append(fields, param)
		existing[param.TerraformName] = true
	}
	return fields
}

func pathParams(operation *yaml.Node) []FieldDef {
	return parametersByLocation(operation, "path")
}

func queryParams(operation *yaml.Node) []FieldDef {
	return parametersByLocation(operation, "query")
}

func parametersByLocation(operation *yaml.Node, location string) []FieldDef {
	parameters, ok := mappingValue(operation, "parameters")
	if !ok || parameters.Kind != yaml.SequenceNode {
		return nil
	}
	var params []FieldDef
	for _, parameter := range parameters.Content {
		if scalarValue(parameter, "in") != location {
			continue
		}
		if location == "query" && !boolAnnotation(parameter, "required") {
			continue
		}
		apiName := scalarValue(parameter, "name")
		field := FieldDef{
			APIName:       apiName,
			TerraformName: snake(apiName),
			GoName:        exportName(apiName),
			Type:          "string",
			Description:   scalarValue(parameter, "description"),
			Required:      true,
			ForceNew:      true,
		}
		if renamed := scalarValue(parameter, "x-terraform-name"); renamed != "" {
			field.TerraformName = renamed
			field.GoName = exportName(renamed)
		}
		if schema, ok := mappingValue(parameter, "schema"); ok {
			if fixedValue := fixedValueAnnotation(schema); fixedValue != "" {
				field.FixedValue = fixedValue
				field.Required = false
				field.Optional = true
				field.Computed = true
			}
		}
		if location == "path" {
			field.PathParam = true
		} else {
			field.QueryParam = true
		}
		params = append(params, field)
	}
	return params
}

func appendQueryParams(fields []FieldDef, params []FieldDef) []FieldDef {
	existing := map[string]bool{}
	for _, field := range fields {
		existing[field.TerraformName] = true
	}
	for _, param := range params {
		// Fixed query selectors are part of API routing, not configuration.
		// A response property with the same name retains its schema semantics.
		if param.FixedValue != "" {
			continue
		}
		if existing[param.TerraformName] {
			for index := range fields {
				if fields[index].TerraformName == param.TerraformName {
					if fields[index].FixedValue == "" && fields[index].DefaultValue == "" {
						fields[index].Required = true
						fields[index].Optional = false
						fields[index].Computed = false
					} else {
						fields[index].Required = false
						fields[index].Optional = true
						fields[index].Computed = true
					}
					// A create-time query parameter is not necessarily resource identity.
					// If PATCH accepts the same field, Terraform can update it in place.
					fields[index].ForceNew = fields[index].ForceNew || !fields[index].UpdateField
					fields[index].QueryParam = true
				}
			}
			continue
		}
		fields = append(fields, param)
		existing[param.TerraformName] = true
	}
	return fields
}

func requestSchema(operation *yaml.Node) *yaml.Node {
	mediaType := requestJSONMediaType(operation)
	if mediaType == nil {
		return nil
	}
	schema, _ := mappingValue(mediaType, "schema")
	return schema
}

func resetBody(operation *yaml.Node) any {
	node, ok := mappingValue(operation, "x-terraform-delete-reset-body")
	if !ok {
		return nil
	}
	var output any
	if err := node.Decode(&output); err != nil {
		return nil
	}
	return output
}

func requestExamples(operation, examples *yaml.Node) []ExampleDef {
	mediaType := requestJSONMediaType(operation)
	if mediaType == nil {
		return nil
	}

	var defs []ExampleDef
	exampleItems, ok := mappingValue(mediaType, "examples")
	if ok && exampleItems.Kind == yaml.MappingNode {
		for index := 0; index < len(exampleItems.Content); index += 2 {
			name := exampleItems.Content[index].Value
			example := resolveExample(exampleItems.Content[index+1], examples)
			value, ok := mappingValue(example, "value")
			if !ok {
				continue
			}
			decoded, err := decodeExampleValue(value)
			if err != nil {
				continue
			}
			defs = append(defs, ExampleDef{
				Name:    name,
				Summary: scalarValue(example, "summary"),
				Value:   decoded,
			})
		}
	}
	if len(defs) > 0 {
		return defs
	}

	example, ok := mappingValue(mediaType, "example")
	if !ok {
		return nil
	}
	decoded, err := decodeExampleValue(example)
	if err != nil {
		return nil
	}
	return []ExampleDef{{Name: "example", Value: decoded}}
}

func requestJSONMediaType(operation *yaml.Node) *yaml.Node {
	requestBody, ok := mappingValue(operation, "requestBody")
	if !ok {
		return nil
	}
	content, ok := mappingValue(requestBody, "content")
	if !ok || content.Kind != yaml.MappingNode {
		return nil
	}
	mediaType, ok := mappingValue(content, "application/json")
	if !ok {
		return nil
	}
	return mediaType
}

func resolveExample(example, examples *yaml.Node) *yaml.Node {
	ref, ok := mappingValue(example, "$ref")
	if !ok || ref.Kind != yaml.ScalarNode {
		return example
	}
	name := strings.TrimPrefix(ref.Value, "#/components/examples/")
	if name == ref.Value || examples == nil {
		return example
	}
	resolved, ok := mappingValue(examples, name)
	if !ok {
		return example
	}
	return resolved
}

func decodeExampleValue(node *yaml.Node) (any, error) {
	var value any
	if err := node.Decode(&value); err != nil {
		return nil, err
	}
	return value, nil
}

func responseSchema(operation *yaml.Node) *yaml.Node {
	responses, ok := mappingValue(operation, "responses")
	if !ok || responses.Kind != yaml.MappingNode {
		return nil
	}
	for _, status := range []string{"200", "201", "202"} {
		if schema := responseJSONSchema(responses, status); schema != nil {
			return schema
		}
	}
	for index := 0; index < len(responses.Content); index += 2 {
		if schema := responseJSONSchema(responses, responses.Content[index].Value); schema != nil {
			return schema
		}
	}
	return nil
}

func responseJSONSchema(responses *yaml.Node, status string) *yaml.Node {
	response, ok := mappingValue(responses, status)
	if !ok {
		return nil
	}
	content, ok := mappingValue(response, "content")
	if !ok || content.Kind != yaml.MappingNode {
		return nil
	}
	mediaType, ok := mappingValue(content, "application/json")
	if !ok {
		return nil
	}
	schema, _ := mappingValue(mediaType, "schema")
	return schema
}

func schemaRefName(node *yaml.Node) string {
	if node == nil {
		return ""
	}
	if name := directSchemaRefName(node); name != "" {
		return name
	}
	for _, key := range []string{"allOf", "oneOf"} {
		items, ok := mappingValue(node, key)
		if !ok || items.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range items.Content {
			if name := schemaRefName(item); name != "" {
				return name
			}
		}
	}
	if items, ok := mappingValue(node, "items"); ok {
		return schemaRefName(items)
	}
	return ""
}

func directSchemaRefName(node *yaml.Node) string {
	if node == nil {
		return ""
	}
	if ref, ok := mappingValue(node, "$ref"); ok {
		return strings.TrimPrefix(ref.Value, "#/components/schemas/")
	}
	return ""
}

func schemaPropertySet(schema *yaml.Node) map[string]bool {
	set := map[string]bool{}
	properties, ok := mappingValue(schema, "properties")
	if !ok || properties.Kind != yaml.MappingNode {
		return set
	}
	for index := 0; index < len(properties.Content); index += 2 {
		set[properties.Content[index].Value] = true
	}
	return set
}

func resolvedSchemaPropertySet(schema, schemas *yaml.Node) (map[string]bool, error) {
	resolved, ok, err := objectSchema(schema, schemas)
	if err != nil {
		return nil, err
	}
	if ok {
		return schemaPropertySet(resolved), nil
	}
	return schemaPropertySet(schema), nil
}

func requiredSet(schema *yaml.Node) map[string]bool {
	set := map[string]bool{}
	required, ok := mappingValue(schema, "required")
	if !ok || required.Kind != yaml.SequenceNode {
		return set
	}
	for _, item := range required.Content {
		set[item.Value] = true
	}
	return set
}

func schemaType(node *yaml.Node) string {
	typ := scalarValue(node, "type")
	switch typ {
	case "string", "boolean", "integer", "number", "array", "object":
		return typ
	default:
		if ref, ok := mappingValue(node, "$ref"); ok && ref.Kind == yaml.ScalarNode {
			return exportName(strings.TrimPrefix(ref.Value, "#/components/schemas/"))
		}
		return "string"
	}
}

func elementType(node *yaml.Node) string {
	items, ok := mappingValue(node, "items")
	if !ok {
		return ""
	}
	return schemaType(items)
}

func lookupSchemas(root *yaml.Node) (*yaml.Node, bool) {
	components, ok := mappingValue(root, "components")
	if !ok || components.Kind != yaml.MappingNode {
		return nil, false
	}
	return mappingValue(components, "schemas")
}

func lookupExamples(root *yaml.Node) (*yaml.Node, bool) {
	components, ok := mappingValue(root, "components")
	if !ok || components.Kind != yaml.MappingNode {
		return nil, false
	}
	return mappingValue(components, "examples")
}

func documentMapping(root *yaml.Node) *yaml.Node {
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		return root.Content[0]
	}
	return root
}

func mappingValue(node *yaml.Node, key string) (*yaml.Node, bool) {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil, false
	}
	for index := 0; index < len(node.Content); index += 2 {
		if node.Content[index].Value == key {
			return node.Content[index+1], true
		}
	}
	return nil, false
}

func scalarValue(node *yaml.Node, key string) string {
	value, ok := mappingValue(node, key)
	if !ok || value.Kind != yaml.ScalarNode {
		return ""
	}
	return value.Value
}

func boolAnnotation(node *yaml.Node, key string) bool {
	value, ok := boolValue(node, key)
	return ok && value
}

func boolValue(node *yaml.Node, key string) (bool, bool) {
	value, ok := mappingValue(node, key)
	if !ok || value.Kind != yaml.ScalarNode {
		return false, false
	}
	switch value.Value {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

func suppressDiffAnnotation(node *yaml.Node) bool {
	value, ok := mappingValue(node, "x-terraform-suppress-diff")
	if !ok || value.Kind != yaml.ScalarNode {
		return false
	}
	switch strings.ToLower(value.Value) {
	case "true", "explicit", "explicit-suppress", "explicit_suppress":
		return true
	default:
		return false
	}
}

func stringAnnotation(node *yaml.Node, key string) (string, bool) {
	value, ok := mappingValue(node, key)
	if !ok || value.Kind != yaml.ScalarNode {
		return "", false
	}
	return value.Value, true
}

func fixedValueAnnotation(node *yaml.Node) string {
	if value := scalarValue(node, "x-terraform-fixed-value"); value != "" {
		return value
	}
	return scalarValue(node, "const")
}

func snake(value string) string {
	var output bytes.Buffer
	var previousLower bool
	for index, r := range value {
		if r == '-' || r == ' ' {
			output.WriteByte('_')
			previousLower = false
			continue
		}
		if unicode.IsUpper(r) && index > 0 && previousLower {
			output.WriteByte('_')
		}
		if r == '_' {
			output.WriteByte('_')
			previousLower = false
			continue
		}
		output.WriteRune(unicode.ToLower(r))
		previousLower = unicode.IsLower(r) || unicode.IsDigit(r)
	}
	return output.String()
}

func exportName(value string) string {
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == '_' || r == '-' || r == ' ' || r == '/'
	})
	var output strings.Builder
	for _, part := range parts {
		if part == "" {
			continue
		}
		lower := strings.ToLower(part)
		if initialism, ok := initialisms[lower]; ok {
			output.WriteString(initialism)
			continue
		}
		runes := []rune(part)
		runes[0] = unicode.ToUpper(runes[0])
		output.WriteString(string(runes))
	}
	name := output.String()
	for lower, initialism := range initialisms {
		name = strings.ReplaceAll(name, exportPlain(lower), initialism)
	}
	return name
}

var initialisms = map[string]string{
	"acl":  "ACL",
	"api":  "API",
	"id":   "ID",
	"url":  "URL",
	"uri":  "URI",
	"json": "JSON",
	"tls":  "TLS",
}

func exportPlain(value string) string {
	if value == "" {
		return ""
	}
	runes := []rune(value)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}
