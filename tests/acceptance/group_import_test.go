package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func TestHybridGroupImportWithoutWorkers(t *testing.T) {
	for _, method := range []string{"cli", "block"} {
		t.Run(method, func(t *testing.T) {
			const address = "criblio_group.hybrid"
			const legacy = "/api/v1/master/groups/hybrid_group"
			const stream = "/api/v1/products/stream/groups/hybrid_group"
			group := map[string]any{"id": "hybrid_group", "onPrem": true, "workerCount": 0}
			var mu sync.Mutex
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				switch {
				case req.Method == http.MethodGet && req.URL.Path == legacy:
					fmt.Fprint(w, `{"count":0,"items":[]}`)
					return
				case req.Method == http.MethodGet && req.URL.Path == stream:
					if group == nil {
						http.NotFound(w, req)
						return
					}
				case req.Method == http.MethodPatch && req.URL.Path == stream:
					var patch struct{ Description string }
					if err := json.NewDecoder(req.Body).Decode(&patch); err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					group["description"] = patch.Description
				case req.Method == http.MethodDelete && req.URL.Path == stream:
					group = nil
					w.WriteHeader(http.StatusNoContent)
					return
				default:
					t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
					http.NotFound(w, req)
					return
				}
				if err := json.NewEncoder(w).Encode(map[string]any{"items": []any{group}}); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			const configBody = `resource "criblio_group" "hybrid" {
  id = "hybrid_group"
  product = "stream"
  on_prem = true
`
			const config = configBody + "}"
			first := resource.TestStep{
				Config: config, ResourceName: address, ImportState: true,
				ImportStateId: "hybrid_group", ImportStatePersist: true,
			}
			var versionChecks []tfversion.TerraformVersionCheck
			if method == "block" {
				versionChecks = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_5_0)}
				first = resource.TestStep{Config: config + `
import {
  to = criblio_group.hybrid
  id = "hybrid_group"
}`, Check: resource.TestCheckResourceAttr(address, "product", "stream")}
			}
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories:  fixtureProviderFactory(server.URL),
				TerraformVersionChecks:    versionChecks,
				PreventPostDestroyRefresh: true,
				Steps: []resource.TestStep{
					first, {Config: config, PlanOnly: true},
					{Config: configBody + `  description = "updated"
}`, Check: resource.TestCheckResourceAttr(address, "description", "updated")},
				},
			})
			mu.Lock()
			defer mu.Unlock()
			if group != nil {
				t.Error("destroy left the imported group on the product route")
			}
		})
	}
}
