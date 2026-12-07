package tests

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func TestHybridGroupImportWithoutWorkers(t *testing.T) {
	for _, method := range []string{"cli", "block"} {
		t.Run(method, func(t *testing.T) {
			const address = "criblio_group.hybrid"
			const legacy = "/api/v1/master/groups/GROUP"
			const stream = "/api/v1/products/stream/groups/GROUP"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case req.Method == http.MethodGet && req.URL.Path == legacy:
					fmt.Fprint(w, `{"count":0,"items":[]}`)
				case req.Method == http.MethodGet && req.URL.Path == stream:
					fmt.Fprint(w, `{"count":1,"items":[{"id":"GROUP","onPrem":true,"workerCount":0}]}`)
				case req.Method == http.MethodDelete && req.URL.Path == legacy:
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
					http.NotFound(w, req)
				}
			}))
			defer server.Close()
			const config = `resource "criblio_group" "hybrid" {
  id = "GROUP"
  product = "stream"
  on_prem = true
}`
			first := resource.TestStep{
				Config: config, ResourceName: address, ImportState: true,
				ImportStateId: "GROUP", ImportStatePersist: true,
			}
			var versionChecks []tfversion.TerraformVersionCheck
			if method == "block" {
				versionChecks = []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_5_0)}
				first = resource.TestStep{Config: config + `
import {
  to = criblio_group.hybrid
  id = "GROUP"
}`, Check: resource.TestCheckResourceAttr(address, "product", "stream")}
			}
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories:  fixtureProviderFactory(server.URL),
				TerraformVersionChecks:    versionChecks,
				PreventPostDestroyRefresh: true,
				Steps:                     []resource.TestStep{first, {Config: config, PlanOnly: true}},
			})
		})
	}
}
