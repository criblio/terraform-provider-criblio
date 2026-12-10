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
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// searchDatasetLakehouseServerFields are the values the API assigns to a
// Lakehouse Dataset, as in TestSearchDatasetLakehousePayloadUsesCriblSearchVariant.
func searchDatasetLakehouseServerFields() map[string]any {
	return map[string]any{
		"type":                      "cribl_search",
		"timeCreated":               1796238978496,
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

// searchDatasetLakehouseAPI fakes the Datasets endpoint. It records every PATCH
// body and, like another user favoriting the Dataset meanwhile, bumps
// favoriteCount on each update.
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
				count, _ := datasets[id]["favoriteCount"].(int)
				datasets[id]["favoriteCount"] = count + 1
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

// expectUnknownAttributes requires exactly these attribute paths to be unknown.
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

// End to end with the Terraform CLI (#246): refresh stores what the API returns,
// a change plans only server-owned values as unknown, and updates send no
// server-owned values.
func TestSearchDatasetLakehouseRefreshLifecycle(t *testing.T) {
	var patches []map[string]any
	server := searchDatasetLakehouseAPI(t, &patches)
	defer server.Close()
	client := restclient.New(restclient.Config{BaseURL: server.URL, BearerToken: "test-token"})

	config := func(description string, retention int, accelerated bool) string {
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
    description      = "` + description + `"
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
	const (
		address     = "criblio_search_dataset.test"
		block       = "cribl_search_dataset."
		description = "Cribl Stream Logs from Organizations"
	)
	serverOwned := []string{
		block + "cache_connection_info", block + "engine_deleted", block + "favorite_count",
		block + "favorites", block + "is_favorited", block + "managed_by", block + "time_created",
		block + "view_name", block + "metadata.earliest", block + "metadata.field_list",
		block + "metadata.latest_run_info", block + "metadata.scan_mode",
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"criblio": providerserver.NewProtocol6WithError(&searchDatasetIDTestProvider{
				CriblioProvider: CriblioProvider{version: "test"}, client: client,
			}),
		},
		Steps: []resource.TestStep{
			{
				Config: config(description, 30, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", "stream_logs_v1"),
					resource.TestCheckResourceAttr(address, "description", description),
					resource.TestCheckResourceAttr(address, "provider_id", "lakehouse"),
					resource.TestCheckResourceAttr(address, "type", "cribl_search"),
					resource.TestCheckResourceAttr(address, block+"auto_detect_region", "true"),
					resource.TestCheckResourceAttr(address, block+"engine_deleted", "false"),
					resource.TestCheckResourceAttr(address, block+"event_storage_schema_version", "1"),
					resource.TestCheckResourceAttr(address, block+"expected_relative_time_range.latest", "1d"),
					resource.TestCheckResourceAttr(address, block+"favorite_count", "0"),
					resource.TestCheckResourceAttr(address, block+"time_created", "1796238978496"),
					resource.TestCheckResourceAttr(address, block+"metadata.enable_acceleration", "false"),
				),
			},
			{Config: config(description, 30, false), PlanOnly: true},
			{
				Config:      config(description, 30, true),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Dataset acceleration is not supported for Lakehouse`),
			},
			// favoriteCount changes during this apply; planning it as unknown
			// avoids "Provider produced inconsistent result after apply".
			{
				Config: config(description, 60, false),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					expectUnknownAttributes{address: address, want: serverOwned},
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, block+"retention_period", "60"),
					resource.TestCheckResourceAttr(address, block+"favorite_count", "1"),
					func(*terraform.State) error {
						if len(patches) != 1 {
							return fmt.Errorf("got %d PATCH requests, want 1", len(patches))
						}
						got := slices.Sorted(maps.Keys(patches[0]))
						want := []string{"autoDetectRegion", "breakerRulesets", "description", "engine",
							"eventStorageSchemaVersion", "expectedRelativeTimeRange", "filter", "id", "metadata",
							"partitioningScheme", "provider", "retentionPeriod", "searchVersion",
							"skipEventTimeFilter", "staleChannelFlushMs", "storageClasses", "type"}
						if !slices.Equal(got, want) {
							return fmt.Errorf("PATCH body keys:\n  got:  %v\n  want: %v", got, want)
						}
						if metadata := fmt.Sprint(patches[0]["metadata"]); metadata != "map[enableAcceleration:false]" {
							return fmt.Errorf("PATCH metadata = %s, want only enableAcceleration", metadata)
						}
						return nil
					},
				),
			},
			{Config: config(description, 60, false), PlanOnly: true},
			// Editing the block's description updates the top-level one.
			{
				Config: config("Edited", 60, false),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectKnownValue(address, tfjsonpath.New("description"), knownvalue.StringExact("Edited")),
				}},
				Check: resource.TestCheckResourceAttr(address, "description", "Edited"),
			},
			{ResourceName: address, ImportState: true, ImportStateId: "stream_logs_v1", ImportStateVerify: true},
		},
	})
}
