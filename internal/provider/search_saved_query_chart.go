package provider

import "fmt"

func savedQueryChartFields(chart any) []any {
	config, _ := chart.(map[string]any)
	visualization, _ := config["visualization"].(map[string]any)
	fieldsConfig, _ := visualization["fieldsConfig"].(map[string]any)
	fields, _ := fieldsConfig["fields"].([]any)
	return fields
}

func savedQueryChartFieldsFromAPI(chart any) {
	for _, item := range savedQueryChartFields(chart) {
		field, _ := item.(map[string]any)
		// observedTypes exists only in the Terraform model.
		delete(field, "observedTypes")
		if observed, ok := field["type"].([]any); ok {
			field["observedTypes"] = observed
			delete(field, "type")
		}
	}
}

func savedQueryChartFieldsToAPI(chart any) error {
	for i, item := range savedQueryChartFields(chart) {
		field, _ := item.(map[string]any)
		if observed, ok := field["observedTypes"]; ok {
			if field["type"] != nil {
				return fmt.Errorf("chart_config.visualization.fields_config.fields[%d]: configure either type or observed_types", i)
			}
			field["type"] = observed
			delete(field, "observedTypes")
		}
	}
	return nil
}
