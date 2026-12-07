package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/criblio/terraform-provider-criblio/internal/restclient"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// searchDatasetLakehouseServerFields are the values the API assigns to a
// Lakehouse Dataset on its own, matching the response captured in
// TestSearchDatasetLakehousePayloadUsesCriblSearchVariant.
func searchDatasetLakehouseServerFields() map[string]any {
	return map[string]any{
		"type":                      "cribl_search",
		"autoDetectRegion":          true,
		"engineDeleted":             false,
		"eventStorageSchemaVersion": 1,
		"expectedRelativeTimeRange": map[string]any{"latest": "1d"},
		"favoriteCount":             0,
		"favorites":                 []any{},
		"isFavorited":               false,
		"partitioningScheme":        "none",
		"skipEventTimeFilter":       false,
		"staleChannelFlushMs":       10000,
		"storageClasses":            []any{},
	}
}

// searchDatasetLakehouseAPI fakes the Datasets endpoint for one Lakehouse
// Dataset: it stores what the provider writes, merges PATCH bodies, and adds
// the values the API owns, so a refresh sees a realistic response. Every PATCH
// body is appended to patches.
func searchDatasetLakehouseAPI(t *testing.T, patches *[]map[string]any) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	datasets := map[string]map[string]any{}
	const base = "/api/v1/m/default_search/search/datasets"
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if req.URL.Path != base && !strings.HasPrefix(req.URL.Path, base+"/") {
			t.Errorf("unexpected API path %s", req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		id := strings.TrimPrefix(req.URL.Path, base+"/")
		switch req.Method {
		case http.MethodPost, http.MethodPatch:
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Errorf("decode request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.Method == http.MethodPost {
				id, _ = body["id"].(string)
				stored := searchDatasetLakehouseServerFields()
				maps.Copy(stored, body)
				datasets[id] = stored
			} else {
				if datasets[id] == nil {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				*patches = append(*patches, maps.Clone(body))
				maps.Copy(datasets[id], body)
			}
		case http.MethodGet:
			if datasets[id] == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
		case http.MethodDelete:
			delete(datasets, id)
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			t.Errorf("unexpected method %s", req.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		response := maps.Clone(datasets[id])
		// The API reports the latest acceleration run inside metadata.
		if metadata, ok := response["metadata"].(map[string]any); ok {
			metadata = maps.Clone(metadata)
			if _, ok := metadata["latestRunInfo"]; !ok {
				metadata["latestRunInfo"] = map[string]any{}
			}
			response["metadata"] = metadata
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"items": []any{response}}); err != nil {
			t.Errorf("encode response: %v", err)
		}
	}))
}

// expectUnknownAttributes fails unless the planned change for address leaves
// exactly the given attribute paths unknown ("known after apply").
type expectUnknownAttributes struct {
	address string
	want    []string
}

func (e expectUnknownAttributes) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, change := range req.Plan.ResourceChanges {
		if change.Address != e.address {
			continue
		}
		var got []string
		collectUnknownPaths("", change.Change.AfterUnknown, &got)
		slices.Sort(got)
		want := slices.Clone(e.want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			resp.Error = fmt.Errorf("unknown attributes in plan:\n  got:  %v\n  want: %v", got, want)
		}
		return
	}
	resp.Error = fmt.Errorf("no planned change for %s", e.address)
}

func collectUnknownPaths(prefix string, value any, paths *[]string) {
	switch typed := value.(type) {
	case bool:
		if typed {
			*paths = append(*paths, prefix)
		}
	case map[string]any:
		for key, nested := range typed {
			name := key
			if prefix != "" {
				name = prefix + "." + key
			}
			collectUnknownPaths(name, nested, paths)
		}
	case []any:
		for index, nested := range typed {
			collectUnknownPaths(fmt.Sprintf("%s[%d]", prefix, index), nested, paths)
		}
	}
}

// Recreate GitHub issue #246 end to end with the Terraform CLI: refresh a
// Lakehouse Dataset, then plan the reporter's change, enabling acceleration.
func TestSearchDatasetLakehouseRefreshLifecycle(t *testing.T) {
	var patches []map[string]any
	server := searchDatasetLakehouseAPI(t, &patches)
	defer server.Close()
	client := restclient.New(restclient.Config{BaseURL: server.URL, BearerToken: "test-token"})

	// The reporter's plan hides 8 unchanged block attributes, so these seven
	// were configured; type comes from its schema default.
	config := func(accelerated bool, retention int) string {
		metadata := `{ enable_acceleration = false }`
		if accelerated {
			metadata = `{
      enable_acceleration = true
      earliest            = "-30d"
      scan_mode           = "detailed"
      field_list          = ["tenantId", "channel", "level", "service"]
    }`
		}
		return `resource "criblio_search_dataset" "test" {
  cribl_search_dataset = {
    id               = "stream_logs_v1"
    description      = "Cribl Stream Logs from Organizations"
    provider_id      = "lakehouse"
    engine           = "tf_testing"
    breaker_rulesets = ["Cribl Search"]
    filter           = "true"
    search_version   = "v1"
    retention_period = ` + fmt.Sprint(retention) + `
    metadata         = ` + metadata + `
  }
}`
	}
	const address = "criblio_search_dataset.test"
	block := "cribl_search_dataset."
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"criblio": providerserver.NewProtocol6WithError(&searchDatasetIDTestProvider{
				CriblioProvider: CriblioProvider{version: "test"}, client: client,
			}),
		},
		Steps: []resource.TestStep{
			// Refresh writes every value the API returns into state.
			{
				Config: config(false, 30),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", "stream_logs_v1"),
					resource.TestCheckResourceAttr(address, "description", "Cribl Stream Logs from Organizations"),
					resource.TestCheckResourceAttr(address, "provider_id", "lakehouse"),
					resource.TestCheckResourceAttr(address, "type", "cribl_search"),
					resource.TestCheckResourceAttr(address, block+"auto_detect_region", "true"),
					resource.TestCheckResourceAttr(address, block+"engine_deleted", "false"),
					resource.TestCheckResourceAttr(address, block+"event_storage_schema_version", "1"),
					resource.TestCheckResourceAttr(address, block+"expected_relative_time_range.latest", "1d"),
					resource.TestCheckResourceAttr(address, block+"favorite_count", "0"),
					resource.TestCheckResourceAttr(address, block+"favorites.#", "0"),
					resource.TestCheckResourceAttr(address, block+"is_favorited", "false"),
					resource.TestCheckResourceAttr(address, block+"partitioning_scheme", "none"),
					resource.TestCheckResourceAttr(address, block+"skip_event_time_filter", "false"),
					resource.TestCheckResourceAttr(address, block+"stale_channel_flush_ms", "10000"),
					resource.TestCheckResourceAttr(address, block+"storage_classes.#", "0"),
					resource.TestCheckResourceAttr(address, block+"metadata.enable_acceleration", "false"),
				),
			},
			// An unchanged configuration plans nothing.
			{Config: config(false, 30), PlanOnly: true},
			// The reporter's change. The live API rejects legacy acceleration on
			// Lakehouse Datasets with HTTP 500, so it is refused at plan time.
			{
				Config:      config(true, 30),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Dataset acceleration is not supported for Lakehouse`),
			},
			// A change the API accepts. Only the values the API can start
			// returning during this apply may be unknown.
			{
				Config: config(false, 60),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					expectUnknownAttributes{address: address, want: []string{
						block + "cache_connection_info",
						block + "metadata.latest_run_info",
					}},
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, block+"retention_period", "60"),
					// The update sends what the configuration sets, plus the type
					// default, and none of the values the API owns.
					func(*terraform.State) error {
						if len(patches) != 1 {
							return fmt.Errorf("got %d PATCH requests, want 1", len(patches))
						}
						body := patches[0]
						got := slices.Sorted(maps.Keys(body))
						want := []string{"breakerRulesets", "description", "engine", "filter", "id",
							"metadata", "provider", "retentionPeriod", "searchVersion", "type"}
						if !slices.Equal(got, want) {
							return fmt.Errorf("PATCH body keys:\n  got:  %v\n  want: %v", got, want)
						}
						if metadata := fmt.Sprint(body["metadata"]); metadata != "map[enableAcceleration:false]" {
							return fmt.Errorf("PATCH metadata = %s, want only enableAcceleration", metadata)
						}
						return nil
					},
				),
			},
			// Once applied, the change converges.
			{Config: config(false, 60), PlanOnly: true},
			{ResourceName: address, ImportState: true, ImportStateId: "stream_logs_v1", ImportStateVerify: true},
		},
	})
}
