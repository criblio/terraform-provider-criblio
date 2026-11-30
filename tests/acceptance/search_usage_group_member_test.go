package tests

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/criblio/terraform-provider-criblio/internal/restclient"
)

// searchUsageGroupMembersServer serves the Search member listing the test uses
// to resolve a principal, in the shape the API returns.
func searchUsageGroupMembersServer(t *testing.T, body string) *restclient.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/api/v1"+searchUsageGroupMembersPath {
			t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
			http.NotFound(w, req)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(body)); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	return restclient.New(restclient.Config{BaseURL: server.URL, BearerToken: "test-token"})
}

// The environment names a specific member and wins over the authenticated
// principal, so an operator can still point the test at a chosen account.
func TestSearchUsageGroupDesignatedMemberWins(t *testing.T) {
	t.Setenv(searchUsageGroupUserIDEnv, "oidc|Example|12345")
	t.Setenv(searchUsageGroupUserEmailEnv, "member@example.com")

	member := searchUsageGroupDesignatedMember()
	if member == nil {
		t.Fatal("designated member not resolved")
	}
	if member.ID != "oidc|Example|12345" || member.Email != "member@example.com" {
		t.Fatalf("unexpected member: %+v", member)
	}
}

// Half-configured is not configured: the membership record carries an email the
// test asserts, so an ID on its own cannot be used.
func TestSearchUsageGroupDesignatedMemberNeedsBoth(t *testing.T) {
	t.Setenv(searchUsageGroupUserIDEnv, "oidc|Example|12345")
	t.Setenv(searchUsageGroupUserEmailEnv, "")

	if member := searchUsageGroupDesignatedMember(); member != nil {
		t.Fatalf("expected no member without an email, got %+v", member)
	}
}

// With no designated member, CI covers assignment with the credential it
// authenticates as: an API credential is a Search member listed as
// <client-id>@clients.
func TestSearchUsageGroupCredentialMemberResolvesFromListing(t *testing.T) {
	t.Setenv("CRIBL_CLIENT_ID", "AbC123")
	client := searchUsageGroupMembersServer(t, `{"items":[
		{"id":"oidc|Example|12345","email":"someone@example.com"},
		{"id":"AbC123@clients","email":"creator@example.com"}
	],"count":2}`)

	member := searchUsageGroupCredentialMember(t, client)
	if member == nil {
		t.Fatal("credential principal not resolved from the member listing")
	}
	if member.ID != "AbC123@clients" || member.Email != "creator@example.com" {
		t.Fatalf("unexpected member: %+v", member)
	}
}

// A credential the deployment does not list is not usable: the Usage Group API
// accepts an unknown ID with a 200 and then drops it, which would assert
// nothing. Coverage is skipped instead.
func TestSearchUsageGroupCredentialMemberSkipsWhenAbsent(t *testing.T) {
	t.Setenv("CRIBL_CLIENT_ID", "AbC123")
	client := searchUsageGroupMembersServer(t, `{"items":[{"id":"oidc|Example|12345","email":"someone@example.com"}],"count":1}`)

	if member := searchUsageGroupCredentialMember(t, client); member != nil {
		t.Fatalf("expected no member for an unlisted credential, got %+v", member)
	}
}

// A listing entry without an email cannot be asserted against.
func TestSearchUsageGroupCredentialMemberSkipsWithoutEmail(t *testing.T) {
	t.Setenv("CRIBL_CLIENT_ID", "AbC123")
	client := searchUsageGroupMembersServer(t, `{"items":[{"id":"AbC123@clients"}],"count":1}`)

	if member := searchUsageGroupCredentialMember(t, client); member != nil {
		t.Fatalf("expected no member without an email, got %+v", member)
	}
}

// On-prem and bearer-token runs have no client ID, so nothing is resolved and
// no request is made.
func TestSearchUsageGroupCredentialMemberSkipsWithoutClientID(t *testing.T) {
	t.Setenv("CRIBL_CLIENT_ID", "")
	client := restclient.New(restclient.Config{BaseURL: "https://example.invalid", BearerToken: "test-token"})

	if member := searchUsageGroupCredentialMember(t, client); member != nil {
		t.Fatalf("expected no member without a client ID, got %+v", member)
	}
}
