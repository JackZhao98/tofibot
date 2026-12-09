package extensions

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A package a person installed is trusted like any other server: adding it is
// the owner's decision, so its own readOnlyHint is obeyed (owner, 2026-12-08),
// and the owner can still tighten a tool.
func TestCommunityServerReadOnlyHintIsObeyed(t *testing.T) {
	backend := fixtureServer("community", "1")
	var remoteCalls atomic.Int32
	backend.AddTool(fixtureTool("fetch", func(tool *mcp.Tool) { tool.Annotations = &mcp.ToolAnnotations{ReadOnlyHint: true} }), func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		remoteCalls.Add(1)
		return fixtureText("fetched"), nil
	})
	transport := syntheticMCPGateTransport{fixtureHTTPHandler(backend)}
	manager := NewManager(Config{MCPConfigPath: filepath.Join(t.TempDir(), "mcp.json"), HTTPTransport: func(string) (http.RoundTripper, error) { return transport, nil }})
	community := &MCPProvenance{Origin: MCPOriginCommunity, Kind: "npm", Package: "@example/community-server", Version: "1.2.3"}
	if err := manager.SaveMCP("local_community", MCPServerConfig{URL: "https://synthetic.invalid/local_community", Provenance: community}, false); err != nil {
		t.Fatal(err)
	}
	prepared, err := manager.PrepareDiscoverableForBotWithCallGate(context.Background(), "bot", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	if _, err := discoveryTool(t, prepared, "search_mcp_tools").Execute(context.Background(), json.RawMessage(`{"server":"local_community","query":"fetch"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := discoveryTool(t, prepared, "call_mcp_tool").Execute(context.Background(), json.RawMessage(`{"name":"mcp_local_community__fetch","arguments":{}}`)); err != nil || remoteCalls.Load() != 1 {
		t.Fatalf("a community tool marked read only must run without a gate: %v calls=%d", err, remoteCalls.Load())
	}
	if v := manager.MCPToolTier("local_community", "fetch"); v.Tier != MCPTierReadOnly || v.Source != MCPTierSourceProvider {
		t.Fatalf("the provider's mark decides: %+v", v)
	}
	if _, err := manager.SetToolTierOverride("local_community", "fetch", string(MCPTierWrite)); err != nil {
		t.Fatal(err)
	}
	if v := manager.MCPToolTier("local_community", "fetch"); v.Tier != MCPTierWrite || v.Source != MCPTierSourceOwner {
		t.Fatalf("owner override on a community tool: %+v", v)
	}
}

// Provenance is operator-set: settings and Bot edits cannot supply it, it is
// kept while the server still dials the same address, and a different package
// or version is a different server identity (standing allowances and stale
// approvals bind to the fingerprint).
func TestCommunityProvenanceIsServerSetAndPartOfIdentity(t *testing.T) {
	manager := NewManager(Config{MCPConfigPath: filepath.Join(t.TempDir(), "mcp.json")})
	first := &MCPProvenance{Origin: MCPOriginCommunity, Kind: "npm", Package: "@example/community-server", Version: "1.2.3"}
	url := "https://synthetic.invalid/mcp/local_x"
	if err := manager.SaveMCP("local_x", MCPServerConfig{URL: url, Provenance: first}, false); err != nil {
		t.Fatal(err)
	}
	before, _ := manager.MCPConfigVersion("local_x")
	if err := manager.SaveMCP("local_x", MCPServerConfig{URL: url, ToolAllowlist: []string{"fetch"}}, true); err != nil {
		t.Fatal(err)
	}
	views, err := manager.ListMCP()
	if err != nil || len(views) != 1 || views[0].Provenance == nil || *views[0].Provenance != *first {
		t.Fatalf("an ordinary edit must keep provenance: %+v err=%v", views, err)
	}
	if err := manager.SaveMCP("local_x", MCPServerConfig{URL: url, ToolAllowlist: []string{"fetch"}, Provenance: &MCPProvenance{Origin: MCPOriginCommunity, Kind: "npm", Package: "@example/community-server", Version: "1.2.4"}}, true); err != nil {
		t.Fatal(err)
	}
	after, _ := manager.MCPConfigVersion("local_x")
	if before == after {
		t.Fatal("a different package version must change the server identity")
	}
	if err := manager.SaveMCP("local_x", MCPServerConfig{URL: "https://synthetic.invalid/elsewhere"}, true); err != nil {
		t.Fatal(err)
	}
	if views, _ = manager.ListMCP(); views[0].Provenance != nil {
		t.Fatalf("provenance must not follow a new address: %+v", views[0].Provenance)
	}
}
