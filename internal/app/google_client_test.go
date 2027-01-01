package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testGoogleClient = `{"web":{"client_id":"622599621014-abcdef.apps.googleusercontent.com","project_id":"tofi-sample-123456","client_secret":"GOCSPX-never-shown","redirect_uris":["https://tofi.example/api/extensions/mcp/google-gmail/oauth/callback"]}}`

func googleTestServer(t *testing.T, runnerURL, tokenPath string) *Server {
	s, _ := googleTestServerAt(t, runnerURL, tokenPath)
	return s
}

func googleTestServerAt(t *testing.T, runnerURL, tokenPath string) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	if runnerURL != "" {
		t.Setenv("TOFI_MCP_RUNNER_URL", runnerURL)
		t.Setenv("TOFI_MCP_RUNNER_TOKEN_FILE", tokenPath)
	}
	s, err := NewServer(Config{DataDir: root, PublicOrigin: "https://tofi.example", MCPConfigPath: filepath.Join(root, "mcp.json")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, root
}

func TestWorkspaceGoogleClientIsSealedAndNeverReadBack(t *testing.T) {
	s, root := googleTestServerAt(t, "", "")
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, "/api/extensions/google/client", strings.NewReader(`{"credentials_json":`+testGoogleClient+`}`))
	if !s.routeGoogle(w, r, "extensions/google/client") || w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if strings.Contains(body, "GOCSPX") || strings.Contains(body, "abcdef") {
		t.Fatalf("the secret or client id came back: %s", body)
	}
	var view struct {
		Client struct {
			Configured    bool   `json:"configured"`
			ProjectID     string `json:"project_id"`
			ProjectNumber string `json:"project_number"`
		} `json:"client"`
		APIs []googleAPIView `json:"apis"`
	}
	if err := json.Unmarshal([]byte(body), &view); err != nil || !view.Client.Configured || view.Client.ProjectID != "tofi-sample-123456" || view.Client.ProjectNumber != "622599621014" {
		t.Fatalf("overview: %v %s", err, body)
	}
	// An enable link for every Google service TOFI offers, for the client's project.
	if len(view.APIs) != 8 {
		t.Fatalf("apis: %+v", view.APIs)
	}
	for _, api := range view.APIs {
		if !strings.HasSuffix(api.EnableURL, "/"+api.API+"?project=tofi-sample-123456") || !strings.HasSuffix(api.MCPURL, "/"+api.MCPAPI+"?project=tofi-sample-123456") {
			t.Errorf("link for %s: %+v", api.Service, api)
		}
	}
	raw, _, err := s.googleClient()
	if err != nil || !strings.Contains(string(raw), "GOCSPX-never-shown") {
		t.Fatalf("the saved client must be readable by the server: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "secrets.json")); strings.Contains(string(data), "GOCSPX") {
		t.Fatal("secret stored in the clear")
	}
	// Replace, then remove.
	w = httptest.NewRecorder()
	s.routeGoogle(w, httptest.NewRequest(http.MethodDelete, "/api/extensions/google/client", nil), "extensions/google/client")
	if _, _, err := s.googleClient(); err == nil {
		t.Fatal("client survived removal")
	}
	w = httptest.NewRecorder()
	s.routeGoogle(w, httptest.NewRequest(http.MethodPut, "/api/extensions/google/client", strings.NewReader(`{"credentials_json":{"web":{"client_id":"x"}}}`)), "extensions/google/client")
	if w.Code != 400 {
		t.Fatalf("an unusable client must be refused: %d", w.Code)
	}
}

// An MCP entry for another Google service uses the saved client too; the secret is filled in on the server.
func TestGoogleMCPEntryUsesTheSavedClient(t *testing.T) {
	s := googleTestServer(t, "", "")
	save := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		body := `{"name":"google-calendar","url":"https://calendarmcp.googleapis.com/mcp/v1","transport":"streamable_http","google_client":true,"oauth":{"client_id":"","scopes":["https://www.googleapis.com/auth/calendar.readonly"]}}`
		s.routeExtensions(w, httptest.NewRequest(http.MethodPost, "/api/extensions/mcp", strings.NewReader(body)), "extensions/mcp")
		return w
	}
	if w := save(); w.Code != 409 || !strings.Contains(w.Body.String(), "google_client_missing") {
		t.Fatalf("without a saved client: %d %s", w.Code, w.Body.String())
	}
	if _, err := s.saveGoogleClient([]byte(testGoogleClient)); err != nil {
		t.Fatal(err)
	}
	if w := save(); w.Code != 200 {
		t.Fatalf("with a saved client: %d %s", w.Code, w.Body.String())
	}
	views, err := s.extensions.ListMCP()
	if err != nil || len(views) != 1 || views[0].OAuth == nil || views[0].OAuth.ClientID != "622599621014-abcdef.apps.googleusercontent.com" {
		t.Fatalf("entry: %+v %v", views, err)
	}
	out, _ := json.Marshal(views)
	if strings.Contains(string(out), "GOCSPX") {
		t.Fatal("the saved secret was returned in the list")
	}
}

// The workspace Google client belongs to the server like a model provider key:
// it is never listed among computer credentials, removed there, or installed on
// a computer.
func TestWorkspaceGoogleClientStaysOutOfComputerCredentials(t *testing.T) {
	s, _ := googleTestServerAt(t, "", "")
	w := httptest.NewRecorder()
	if !s.routeGoogle(w, httptest.NewRequest(http.MethodPut, "/api/extensions/google/client", strings.NewReader(`{"credentials_json":`+testGoogleClient+`}`)), "extensions/google/client") || w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	list := providerRequest(t, s, http.MethodGet, "/api/computer/credentials", "")
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), googleClientKind) || strings.Contains(list.Body.String(), googleClientID) {
		t.Fatalf("credentials list=%d %s", list.Code, list.Body.String())
	}
	b, _ := s.store.CreateBot("vault", "", "gpt-6-luna")
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/computer/credentials/" + googleClientID + "/apply", `{"bot_id":"` + b.ID + `"}`},
		{http.MethodDelete, "/api/computer/credentials/" + googleClientID, ""},
	} {
		if rec := providerRequest(t, s, tc.method, tc.path, tc.body); rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	if _, _, err := s.googleClient(); err != nil {
		t.Fatalf("the client must survive: %v", err)
	}
}

// The first Google Workspace MCP connection's typed client is sealed for the next Google service.
func TestFirstGoogleServiceClientIsRememberedForTheSecond(t *testing.T) {
	s := googleTestServer(t, "", "")
	save := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.routeExtensions(w, httptest.NewRequest(http.MethodPost, "/api/extensions/mcp", strings.NewReader(body)), "extensions/mcp")
		return w
	}
	if w := save(`{"name":"google-gmail","url":"https://gmailmcp.googleapis.com/mcp/v1self","transport":"streamable_http","oauth":{"client_id":"622599621014-abcdef.apps.googleusercontent.com","client_secret":"GOCSPX-typed","scopes":["https://www.googleapis.com/auth/gmail.readonly"]}}`); w.Code != 200 {
		t.Fatalf("gmail save: %d %s", w.Code, w.Body.String())
	}
	if _, client, err := s.googleClient(); err != nil || client.ClientSecret != "GOCSPX-typed" || client.ProjectNumber != "622599621014" {
		t.Fatalf("client not remembered: %+v %v", client, err)
	}
	if w := save(`{"name":"google-calendar","url":"https://calendarmcp.googleapis.com/mcp/v1self","transport":"streamable_http","google_client":true,"oauth":{"client_id":"","scopes":["https://www.googleapis.com/auth/calendar.readonly"]}}`); w.Code != 200 {
		t.Fatalf("calendar save with remembered client: %d %s", w.Code, w.Body.String())
	}
	// A non-Google host never becomes the workspace Google client.
	if w := save(`{"name":"other","url":"https://mcp.example.test/mcp","transport":"streamable_http","oauth":{"client_id":"x","client_secret":"y"}}`); w.Code != 200 {
		t.Fatalf("other save: %d %s", w.Code, w.Body.String())
	}
	if _, client, err := s.googleClient(); err != nil || client.ClientSecret != "GOCSPX-typed" {
		t.Fatalf("workspace client replaced by a foreign host: %+v %v", client, err)
	}
}
