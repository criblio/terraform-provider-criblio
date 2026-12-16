package tests

import (
	"fmt"
	"testing"

	"github.com/criblio/terraform-provider-criblio/internal/auth"
	"github.com/criblio/terraform-provider-criblio/internal/restclient"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/stretchr/testify/require"
)

// criblio_destination already adopts out-of-band edits on refresh, which nothing
// covered. Lock that in, and lock in that a single change no longer reports the
// rest of the output block as "(known after apply)" (#246).
func TestDestinationDriftAndPlanNoise(t *testing.T) {
	const (
		name = "criblio_destination.splunk"
		id   = "tf-drift-destination-splunk"
	)
	config := destinationSplunkConfig(id, "Splunk destination")
	updated := destinationSplunkConfig(id, "Splunk destination updated")
	path := "/m/default/system/outputs/" + id

	var client *restclient.Client
	// restclient.Get unwraps the {"items":[...]} envelope, so T is the output itself.
	// Mirror a UI edit: read the deployed output, change one field, send it back.
	driftPort := func(port int) {
		t.Helper()
		body, err := restclient.Get[map[string]any](t.Context(), client, path)
		require.NoError(t, err)
		require.NotNil(t, body)
		require.Equal(t, id, (*body)["id"])
		// status is server-owned and not part of the writable object.
		delete(*body, "status")
		(*body)["port"] = port
		_, err = restclient.Patch[map[string]any, any](t.Context(), client, path, *body)
		require.NoError(t, err)
	}
	readPort := func() float64 {
		t.Helper()
		current, err := restclient.Get[struct {
			Port float64 `json:"port"`
		}](t.Context(), client, path)
		require.NoError(t, err)
		require.NotNil(t, current)
		return current.Port
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactory,
		PreCheck: func() {
			credentials, err := auth.GetCredentials()
			require.NoError(t, err)
			client = restclient.New(restclient.Config{
				BaseURL:     auth.ConstructBaseURL(auth.ConstructBaseURLInput{}, credentials),
				Credentials: credentials,
			})
		},
		Steps: []resource.TestStep{
			{Config: config, Check: resource.TestCheckResourceAttr(name, "output_splunk.port", "9997")},
			// An out-of-band change to a configured attribute must reach state.
			{
				PreConfig:          func() { driftPort(1234) },
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
				Check:              resource.TestCheckResourceAttr(name, "output_splunk.port", "1234"),
			},
			// Applying the configuration pulls the Destination back in line.
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "output_splunk.port", "9997"),
					func(*terraform.State) error {
						require.Equal(t, float64(9997), readPort())
						return nil
					},
				),
			},
			{Config: config, PlanOnly: true},
			// Changing one attribute must not send the hoisted root attributes
			// unknown; they follow the active output block instead. Attributes
			// inside the block still resolve at apply, which is tracked
			// separately (#246).
			{
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(name, tfjsonpath.New("pipeline"), knownvalue.StringExact("passthru")),
					plancheck.ExpectKnownValue(name, tfjsonpath.New("type"), knownvalue.StringExact("splunk")),
				}},
			},
			{Config: updated, PlanOnly: true},
		},
	})
}

// Planning the hoisted root attributes from the active output block promises a
// value the apply must return. An edit whose side effects reach those fields
// would break that promise, and Terraform rejects the apply as an inconsistent
// result. Exercise the edits most likely to have side effects: turning on the
// persistent queue, and turning on TLS. The empty plan after each also catches a
// perpetual diff.
func TestDestinationSideEffectsKeepPlanPromise(t *testing.T) {
	const (
		name = "criblio_destination.splunk"
		id   = "tf-side-effect-destination-splunk"
	)
	body := func(extra string) string {
		return fmt.Sprintf(`
resource "criblio_destination" "splunk" {
  group_id = "default"
  id       = %[1]q

  output_splunk = {
    id              = %[1]q
    type            = "splunk"
    host            = "localhost"
    port            = 9997
    on_backpressure = "block"
    pipeline        = "passthru"
    auth_type       = "manual"
    auth_token      = "s3cret-token"
%[2]s
  }
}
`, id, extra)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactory,
		Steps: []resource.TestStep{
			{Config: body("")},
			// Turning on the persistent queue may make the API fill in pq_path,
			// pq_compress and the other pq_* defaults.
			{
				Config: body(`    pq_mode = "always"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr(name, "output_splunk.auth_token", "s3cret-token"),
			},
			{Config: body(`    pq_mode = "always"`), PlanOnly: true},
			// Turning on TLS may make the API fill in the rest of the tls block.
			{
				Config: body("    pq_mode = \"always\"\n    tls = { disabled = false }"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr(name, "output_splunk.auth_token", "s3cret-token"),
			},
			{Config: body("    pq_mode = \"always\"\n    tls = { disabled = false }"), PlanOnly: true},
		},
	})
}
