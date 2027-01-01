package extensions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Microsoft 365 (Work IQ) signs in through the person's own Entra tenant.
// Entra ID rejects the RFC 8707 resource parameter next to v2.0 scopes
// (AADSTS9010010: the resource does not match the requested scopes), and it
// publishes only OpenID Connect discovery, no RFC 8414 document. These tests
// pin both behaviours; every other authorization server keeps the resource
// binding.
func entraMetadataServer(t *testing.T, authorization, token string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                "https://login.microsoftonline.com/11111111-2222-3333-4444-555555555555/v2.0",
			"authorization_endpoint":                authorization,
			"token_endpoint":                        token,
			"code_challenge_methods_supported":      []string{"S256"},
			"token_endpoint_auth_methods_supported": []string{"client_secret_post", "client_secret_basic"},
		})
	}))
}

func TestEntraAuthorizationURLOmitsResource(t *testing.T) {
	srv := entraMetadataServer(t,
		"https://login.microsoftonline.com/11111111-2222-3333-4444-555555555555/oauth2/v2.0/authorize",
		"https://login.microsoftonline.com/11111111-2222-3333-4444-555555555555/oauth2/v2.0/token")
	defer srv.Close()
	h := NewOAuthHandler(OAuthFlowConfig{
		ClientID: "client", ClientSecret: "secret", RedirectURI: "https://tofi.example/api/extensions/mcp/microsoft-365/oauth/callback",
		AuthServerMetadataURL: srv.URL + "/v2.0/.well-known/openid-configuration",
		Scopes:                []string{"api://workiq.svc.cloud.microsoft/WorkIQAgent.Ask", "offline_access"},
		TokenStore:            NewMemoryTokenStore(), PKCEEnabled: true,
	})
	h.SetBaseURL("https://workiq.svc.cloud.microsoft/mcp")
	raw, err := h.GetAuthorizationURL(context.Background(), "state", "challenge")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query().Get("resource"); got != "" {
		t.Fatalf("Entra authorization URL carries resource=%q; Entra rejects it next to v2.0 scopes", got)
	}
	if got := u.Query().Get("scope"); !strings.Contains(got, "api://workiq.svc.cloud.microsoft/WorkIQAgent.Ask") || !strings.Contains(got, "offline_access") {
		t.Fatalf("scope = %q, want the Work IQ scope and offline_access", got)
	}
	if u.Query().Get("code_challenge_method") != "S256" || u.Query().Get("state") != "state" {
		t.Fatalf("PKCE/state lost: %s", raw)
	}
	if opts := h.resourceOption(); len(opts) != 0 {
		t.Fatalf("token and refresh grants must also omit resource for Entra, got %d options", len(opts))
	}
}

func TestNonEntraAuthorizationURLKeepsResource(t *testing.T) {
	srv := entraMetadataServer(t, "https://auth.example.com/authorize", "https://auth.example.com/token")
	defer srv.Close()
	h := NewOAuthHandler(OAuthFlowConfig{
		ClientID: "client", RedirectURI: "https://tofi.example/callback",
		AuthServerMetadataURL: srv.URL + "/.well-known/oauth-authorization-server",
		Scopes:                []string{"tools"}, TokenStore: NewMemoryTokenStore(), PKCEEnabled: true,
	})
	h.SetBaseURL("https://mcp.example.com/mcp")
	raw, err := h.GetAuthorizationURL(context.Background(), "state", "challenge")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query().Get("resource"); got != "https://mcp.example.com/mcp" {
		t.Fatalf("resource = %q, want the MCP endpoint bound as before", got)
	}
}

func TestIsEntraEndpoint(t *testing.T) {
	for _, raw := range []string{
		"https://login.microsoftonline.com/tenant/oauth2/v2.0/authorize",
		"https://login.microsoftonline.us/tenant/oauth2/v2.0/token",
		"https://login.partner.microsoftonline.cn/tenant/oauth2/v2.0/token",
		"https://sts.windows.net/tenant/",
	} {
		if !isEntraEndpoint(raw) {
			t.Errorf("isEntraEndpoint(%q) = false", raw)
		}
	}
	for _, raw := range []string{
		"https://login.microsoftonline.com.evil.example/authorize",
		"http://login.microsoftonline.com/tenant/oauth2/v2.0/authorize",
		"https://accounts.google.com/o/oauth2/v2/auth",
		"",
		"not a url",
	} {
		if isEntraEndpoint(raw) {
			t.Errorf("isEntraEndpoint(%q) = true", raw)
		}
	}
}

func TestOAuthMetadataCandidatesIncludeEntraDiscovery(t *testing.T) {
	got := oauthMetadataCandidates("https://login.microsoftonline.com/11111111-2222-3333-4444-555555555555/v2.0")
	want := "https://login.microsoftonline.com/11111111-2222-3333-4444-555555555555/v2.0/.well-known/openid-configuration"
	found := false
	for _, candidate := range got {
		if candidate == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("candidates %v do not include Entra's discovery document %s", got, want)
	}
}
