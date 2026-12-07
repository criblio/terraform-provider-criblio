package tests

import (
	"context"
	"fmt"
	"strconv"

	"github.com/criblio/terraform-provider-criblio/internal/provider"
	"github.com/criblio/terraform-provider-criblio/internal/restclient"
	frameworkprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

var (
	providerFactory = map[string]func() (tfprotov6.ProviderServer, error){
		"criblio": func() (tfprotov6.ProviderServer, error) {
			return providerserver.NewProtocol6WithError(provider.New("999.99.9")())()
		},
	}
)

// fixtureProvider binds test resources to the fixture even when the acceptance
// runner has credentials and routing configured for a live deployment.
type fixtureProvider struct {
	provider.CriblioProvider
	client *restclient.Client
}

func (p *fixtureProvider) Configure(_ context.Context, _ frameworkprovider.ConfigureRequest, resp *frameworkprovider.ConfigureResponse) {
	resp.ResourceData = &provider.ProviderClients{RC: p.client}
	resp.DataSourceData = resp.ResourceData
}

func fixtureProviderFactory(serverURL string) map[string]func() (tfprotov6.ProviderServer, error) {
	client := restclient.New(restclient.Config{BaseURL: serverURL, BearerToken: "test"})
	return map[string]func() (tfprotov6.ProviderServer, error){
		"criblio": providerserver.NewProtocol6WithError(&fixtureProvider{client: client}),
	}
}

func testCheckListDataSourceHasItems(name string) resource.TestCheckFunc {
	return resource.TestCheckResourceAttrWith(name, "items.#", func(value string) error {
		count, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("%s items.# is not a number: %w", name, err)
		}
		if count == 0 {
			return fmt.Errorf("%s returned no items", name)
		}
		return nil
	})
}
