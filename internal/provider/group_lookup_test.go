package provider

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/criblio/terraform-provider-criblio/internal/restclient"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestGroupRefreshLookup(t *testing.T) {
	const legacy = "/api/v1/master/groups/Mixed_Case"
	const stream = "/api/v1/products/stream/groups/Mixed_Case"
	const edge = "/api/v1/products/edge/groups/Mixed_Case"
	const hybrid = `{"items":[{"id":"Mixed_Case","onPrem":true}]}`
	const fleet = `{"items":[{"id":"Mixed_Case","isFleet":true}]}`
	for _, tc := range []struct {
		name, product string
		found, body   string
		forbidden     string
		wantPaths     []string
		wantProduct   string
	}{
		{name: "legacy hybrid without type", found: legacy, body: hybrid, wantPaths: []string{legacy}, wantProduct: "stream"},
		{name: "discover fleet", found: edge, body: fleet, wantPaths: []string{legacy, stream, edge}, wantProduct: "edge"},
		{name: "known product", product: "stream", found: stream, body: hybrid, wantPaths: []string{stream}, wantProduct: "stream"},
		{name: "legacy compatibility", product: "edge", found: legacy, body: fleet, wantPaths: []string{edge, legacy}, wantProduct: "edge"},
		{name: "missing", wantPaths: []string{legacy, stream, edge}},
		{name: "legacy read after product permission error", product: "stream", forbidden: stream, found: legacy, body: hybrid, wantPaths: []string{stream, legacy}, wantProduct: "stream"},
		{name: "permission error followed by missing legacy group", product: "stream", forbidden: stream, wantPaths: []string{stream, legacy}},
		{name: "permission error during discovery", forbidden: stream, wantPaths: []string{legacy, stream, edge}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				paths = append(paths, req.URL.Path)
				switch req.URL.Path {
				case tc.found:
					fmt.Fprint(w, tc.body)
				case tc.forbidden:
					w.WriteHeader(http.StatusForbidden)
				default:
					http.NotFound(w, req)
				}
			}))
			defer server.Close()
			r := GroupResource{client: restclient.New(restclient.Config{BaseURL: server.URL, BearerToken: "test"})}
			data := GroupResourceModel{ID: types.StringValue("Mixed_Case")}
			if tc.product != "" {
				data.Product = types.StringValue(tc.product)
			}
			err := r.refreshGroupState(t.Context(), &data)
			switch {
			case tc.forbidden != "" && tc.found == "":
				var httpErr *restclient.HTTPError
				if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusForbidden {
					t.Fatalf("expected permission error, got %v", err)
				}
			case tc.found == "":
				if !restclient.IsNotFound(err) {
					t.Fatalf("expected missing group, got %v", err)
				}
			case err != nil || data.Product.ValueString() != tc.wantProduct:
				t.Fatalf("product = %s, err = %v", data.Product, err)
			}
			if !reflect.DeepEqual(paths, tc.wantPaths) {
				t.Errorf("paths = %v, want %v", paths, tc.wantPaths)
			}
		})
	}
}
