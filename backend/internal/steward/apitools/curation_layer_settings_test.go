package apitools

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestStewardAPICurationLayerSettings(t *testing.T) {
	for _, endpoint := range Endpoints {
		if endpoint.Tool != "api_update_curation_settings" {
			continue
		}
		var schema struct {
			Properties map[string]struct{ Type string }
			Required   []string
		}
		if err := json.Unmarshal(endpoint.Input, &schema); err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"correction_enabled", "correction_paused", "judgement_enabled", "judgement_paused", "description_enabled", "description_paused"} {
			if schema.Properties[field].Type != "boolean" || slices.Contains(schema.Required, field) {
				t.Errorf("%s 应为可选布尔参数，得到 %+v", field, schema)
			}
		}
		return
	}
	t.Fatal("缺少 api_update_curation_settings")
}
