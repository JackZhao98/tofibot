package extensions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// An MCP server like ERPNext's (2026-12-16): 401 with a Bearer challenge, protected-resource metadata at the origin,
// authorization-server metadata with dynamic registration. One without the 401 is not an OAuth server.
func TestRequiresOAuth(t *testing.T) {
	var srv *httptest.Server
	needAuth := true
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/api/v2/mcp":
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			if needAuth {
				w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+srv.URL+`/.well-known/oauth-protected-resource"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			reply(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{}})
		case "/.well-known/oauth-protected-resource":
			reply(map[string]any{"resource": srv.URL, "authorization_servers": []string{srv.URL}})
		case "/.well-known/oauth-authorization-server":
			reply(map[string]any{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/authorize", "token_endpoint": srv.URL + "/token", "registration_endpoint": srv.URL + "/register"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := oauthHTTPClient
	oauthHTTPClient = srv.Client()
	defer func() { oauthHTTPClient = old }()
	ctx := context.Background()
	if !RequiresOAuth(ctx, srv.URL+"/api/v2/mcp") {
		t.Fatal("a 401 endpoint that publishes OAuth metadata requires OAuth")
	}
	needAuth = false
	if RequiresOAuth(ctx, srv.URL+"/api/v2/mcp") {
		t.Fatal("an endpoint that answers without credentials does not")
	}
}
