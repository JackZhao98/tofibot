package extensions

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/oauth2"
)

// A dynamically registered public client has no secret. Frappe/ERPNext lists
// only "none" and "client_secret_basic"; Basic auth with an empty password is
// answered 401, so the client must name itself with client_id in the body.
func TestMCPOAuthPublicClientSendsClientIDInBody(t *testing.T) {
	tokenCalls := 0
	client := &http.Client{Transport: oauthDestinationTransport(func(r *http.Request) (*http.Response, error) {
		body := ""
		switch r.URL.Path {
		case "/metadata":
			body = `{"authorization_endpoint":"https://erp.fixture.test/authorize","token_endpoint":"https://erp.fixture.test/token","token_endpoint_auth_methods_supported":["none","client_secret_basic"],"code_challenge_methods_supported":["S256"]}`
		case "/token":
			tokenCalls++
			if err := r.ParseForm(); err != nil {
				return nil, err
			}
			if r.Header.Get("Authorization") != "" {
				t.Error("a public client must not send Basic auth")
			}
			if r.PostForm.Get("client_id") != "public-client" || r.PostForm.Has("client_secret") {
				t.Errorf("token body: client_id=%q client_secret present=%v", r.PostForm.Get("client_id"), r.PostForm.Has("client_secret"))
			}
			body = `{"access_token":"synthetic-access-token","token_type":"Bearer","expires_in":3600}`
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	old := oauthHTTPClient
	oauthHTTPClient = client
	defer func() { oauthHTTPClient = old }()
	h := NewOAuthHandler(OAuthFlowConfig{ClientID: "public-client", AuthServerMetadataURL: "https://erp.fixture.test/metadata", RedirectURI: "http://127.0.0.1:43821/oauth/callback", TokenStore: NewMemoryTokenStore(), PKCEEnabled: true})
	h.SetBaseURL("https://erp.fixture.test/api/v2/mcp")
	h.SetExpectedState("s")
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, client)
	if err := h.ProcessAuthorizationResponse(ctx, "code", "s", "verifier"); err != nil {
		t.Fatal(err)
	}
	if tokenCalls != 1 {
		t.Fatalf("token calls = %d", tokenCalls)
	}
}
