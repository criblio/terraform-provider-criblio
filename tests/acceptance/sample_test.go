package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func TestSample(t *testing.T) {
	resource.Test(t, sampleTestCase(acctest.RandomWithPrefix("tf-sample")))
}

func TestSampleDiscoveryTimestampTemplateField(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != "/api/v1/m/default/system/samples" {
			http.NotFound(w, req)
			return
		}
		fmt.Fprint(w, `{"totalCount":2,"items":[{"id":"template","tsTemplateField":"clock"},{"id":"plain"}]}`)
	}))
	defer server.Close()

	const address = "data.criblio_samples.test"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: fixtureProviderFactory(server.URL),
		Steps: []resource.TestStep{{
			Config: `data "criblio_samples" "test" { group_id = "default" }`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "items.0.ts_template_field", "clock"),
				resource.TestCheckNoResourceAttr(address, "items.1.ts_template_field"),
			),
		}},
	})
}

func sampleTestCase(name string) resource.TestCase {
	const address = "criblio_sample.test"
	config := func(event, description string) string {
		return fmt.Sprintf(`
resource "criblio_sample" "test" {
  group_id = "default"
  sample_name = %[1]q
  is_template = true
  description = %[3]q
  content = jsonencode([{ _raw = %[2]q, clock = "$${timestamp:%%Y}" }])
  ts_template_field = "clock"
  tags = "terraform,test"
}
resource "criblio_source" "test" {
  group_id = criblio_sample.test.group_id
  id = %[1]q
  input_datagen = {
    type = "datagen"
    disabled = true
    samples = [{ sample = criblio_sample.test.id, events_per_sec = 1 }]
  }
}`, name, event, description)
	}
	importID := func(state *terraform.State) (string, error) {
		instance := state.RootModule().Resources[address]
		if instance == nil || instance.Primary == nil {
			return "", fmt.Errorf("missing sample in state")
		}
		return fmt.Sprintf(`{"group_id":"default","id":%q}`, instance.Primary.ID), nil
	}
	final := config("two", "updated")
	return resource.TestCase{
		ProtoV6ProviderFactories: providerFactory,
		Steps: []resource.TestStep{
			{Config: config("one", "original"), Check: resource.TestCheckResourceAttrPair("criblio_source.test", "input_datagen.samples.0.sample", address, "id")},
			{Config: config("two", "original")},
			{Config: final, Check: resource.TestCheckResourceAttr(address, "description", "updated")},
			{Config: final, PlanOnly: true},
			{ResourceName: address, ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"content"},
				ImportStateIdFunc:       importID},
			{Config: final, PlanOnly: true},
		},
	}
}

// Exercise the same Terraform lifecycle offline and verify the wire-level behavior
// that cannot be observed by comparing Terraform's configured content to state.
func TestSampleTerraformLifecycle(t *testing.T) {
	const prefix = "/api/v1/m/default/system/"
	const sampleID = "s123"
	const name = "sample-test"
	var mu sync.Mutex
	var sample, source map[string]any
	var writes []any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var body map[string]any
		if req.Method == http.MethodPost || req.Method == http.MethodPatch {
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
		}
		var item map[string]any
		switch req.Method + " " + req.URL.Path {
		case "POST " + prefix + "samples", "PATCH " + prefix + "samples/" + sampleID:
			if req.Method == http.MethodPatch && (sample == nil || body["id"] != sampleID || body["created"] != float64(12345)) {
				t.Error("sample update lost existing metadata")
			}
			writes = append(writes, body["context"])
			delete(body, "context")
			sample = body
			sample["id"] = sampleID
			sample["created"] = 12345
			item = sample
		case "GET " + prefix + "samples/" + sampleID:
			item = sample
		case "POST " + prefix + "inputs":
			if sample == nil || !reflect.DeepEqual(body["samples"], []any{map[string]any{"sample": sampleID, "eventsPerSec": float64(1)}}) {
				t.Errorf("source created with invalid sample reference: %v", body["samples"])
			}
			source = body
			item = source
		case "GET " + prefix + "inputs/" + name:
			item = source
		case "DELETE " + prefix + "inputs/" + name:
			source = nil
			w.WriteHeader(http.StatusNoContent)
			return
		case "DELETE " + prefix + "samples/" + sampleID:
			if source != nil {
				t.Error("deleted sample before source")
			}
			sample = nil
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if item == nil {
			http.NotFound(w, req)
			return
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"items": []any{item}}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	testCase := sampleTestCase(name)
	testCase.ProtoV6ProviderFactories = fixtureProviderFactory(server.URL)
	resource.UnitTest(t, testCase)
	mu.Lock()
	defer mu.Unlock()
	events := func(raw string) any {
		return map[string]any{"events": []any{map[string]any{"_raw": raw, "clock": "${timestamp:%Y}"}}}
	}
	if !reflect.DeepEqual(writes, []any{events("one"), events("two"), nil}) {
		t.Errorf("unexpected event writes on create, content update, settings update: %#v", writes)
	}
	if sample != nil || source != nil {
		t.Error("destroy left resource behind")
	}
}

// A plannable import includes the content update that adopts an existing sample.
func TestSampleImportBlockPlan(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet || req.URL.Path != "/api/v1/m/default/system/samples/s123" {
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			http.NotFound(w, req)
			return
		}
		fmt.Fprint(w, `{"items":[{"id":"s123","sampleName":"sample-test","isTemplate":true}]}`)
	}))
	defer server.Close()
	const address = "criblio_sample.test"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: fixtureProviderFactory(server.URL),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_5_0)},
		Steps: []resource.TestStep{{
			Config: `resource "criblio_sample" "test" {
  group_id = "default"
  sample_name = "sample-test"
  is_template = true
  content = jsonencode([{ _raw = "adopt" }])
}`,
			ResourceName: address, ImportState: true, ImportStateId: `{"group_id":"default","id":"s123"}`,
			ImportStateKind: resource.ImportBlockWithID, ExpectNonEmptyPlan: true,
			ImportPlanChecks: resource.ImportPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate)}},
		}},
	})
}
