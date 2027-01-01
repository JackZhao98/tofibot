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

func TestLocalMCPInstallAttachesPrivateRunnerWithoutLeakingToken(t *testing.T) {
	root := t.TempDir()
	tokenPath := filepath.Join(root, "runner-token")
	if err := os.WriteFile(tokenPath, []byte("private-token"), 0600); err != nil {
		t.Fatal(err)
	}
	runner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private-token" {
			t.Errorf("missing private auth")
			w.WriteHeader(401)
			return
		}
		switch {
		case r.URL.Path == "/v1/plugins" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"notes","state":"sleeping"}`))
		case r.URL.Path == "/v1/plugins" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"plugins":[{"id":"notes","state":"sleeping"}]}`))
		case r.URL.Path == "/v1/plugins/notes" && r.Method == http.MethodDelete:
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer runner.Close()
	t.Setenv("TOFI_MCP_RUNNER_URL", runner.URL)
	t.Setenv("TOFI_MCP_RUNNER_TOKEN_FILE", tokenPath)
	s, err := NewServer(Config{DataDir: root, MCPConfigPath: filepath.Join(root, "mcp.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/extensions/local-mcp/install", strings.NewReader(`{"id":"notes","kind":"npm","package":"@example/notes-server","version":"1.2.3","binary":"notes-server"}`))
	if !s.routeLocalMCP(w, request, "extensions/local-mcp/install") || w.Code != http.StatusCreated {
		t.Fatalf("install: %d %s", w.Code, w.Body.String())
	}
	views, err := s.extensions.ListMCP()
	if err != nil || len(views) != 1 || views[0].Name != "local_notes" {
		t.Fatalf("views=%v err=%v", views, err)
	}
	if strings.Contains(views[0].Headers["Authorization"], "private-token") {
		t.Fatal("token leaked through settings")
	}
	w = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodGet, "/api/extensions/local-mcp", nil)
	s.routeLocalMCP(w, request, "extensions/local-mcp")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"available":true`) {
		t.Fatalf("status: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodDelete, "/api/extensions/local-mcp/notes", nil)
	s.routeLocalMCP(w, request, "extensions/local-mcp/notes")
	if w.Code != 200 {
		t.Fatalf("remove: %d %s", w.Code, w.Body.String())
	}
	views, err = s.extensions.ListMCP()
	if err != nil || len(views) != 0 {
		t.Fatalf("remaining views=%v err=%v", views, err)
	}
}

// A removal refused because a task is mid-call answers with the stable code
// plugin_busy and leaves the registered connection untouched.
func TestLocalMCPRemoveBusyKeepsConnectionAndNamesTheReason(t *testing.T) {
	root := t.TempDir()
	tokenPath := filepath.Join(root, "runner-token")
	if err := os.WriteFile(tokenPath, []byte("private-token"), 0600); err != nil {
		t.Fatal(err)
	}
	runner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/plugins" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"notes","state":"sleeping"}`))
		case r.URL.Path == "/v1/plugins" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"plugins":[{"id":"notes","state":"sleeping"}]}`))
		case r.URL.Path == "/v1/plugins/notes" && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":"plugin_busy"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer runner.Close()
	t.Setenv("TOFI_MCP_RUNNER_URL", runner.URL)
	t.Setenv("TOFI_MCP_RUNNER_TOKEN_FILE", tokenPath)
	s, err := NewServer(Config{DataDir: root, MCPConfigPath: filepath.Join(root, "mcp.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w := httptest.NewRecorder()
	s.routeLocalMCP(w, httptest.NewRequest(http.MethodPost, "/api/extensions/local-mcp/install", strings.NewReader(`{"id":"notes","kind":"npm","package":"@example/notes-server","version":"1.2.3","binary":"notes-server"}`)), "extensions/local-mcp/install")
	if w.Code != http.StatusCreated {
		t.Fatalf("install: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	s.routeLocalMCP(w, httptest.NewRequest(http.MethodDelete, "/api/extensions/local-mcp/notes", nil), "extensions/local-mcp/notes")
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Error.Code != "plugin_busy" {
		t.Fatalf("busy removal: %d %s", w.Code, w.Body.String())
	}
	if views, err := s.extensions.ListMCP(); err != nil || len(views) != 1 {
		t.Fatalf("connection changed by a refused removal: %v %v", views, err)
	}
}
