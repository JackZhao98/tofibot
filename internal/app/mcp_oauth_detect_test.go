package app

import (
	"context"
	"os"
	"testing"

	"github.com/JackZhao98/tofibot/internal/extensions"
)

// TestMain keeps every test in this package off the network: saving an MCP server without OAuth would otherwise
// probe its endpoint (detectMCPOAuth). Tests that need the probe set mcpRequiresOAuth themselves.
func TestMain(m *testing.M) {
	mcpRequiresOAuth = func(context.Context, string) bool { return false }
	os.Exit(m.Run())
}

func TestDetectMCPOAuthTurnsOnSignInOnlyWhenNothingElseIsSet(t *testing.T) {
	old := mcpRequiresOAuth
	defer func() { mcpRequiresOAuth = old }()
	probes := 0
	mcpRequiresOAuth = func(context.Context, string) bool { probes++; return true }
	s := &Server{}
	ctx := context.Background()
	if got := s.detectMCPOAuth(ctx, "erp", "https://erp.example.test/mcp", nil, nil, false); got == nil || got.ClientID != "" {
		t.Fatalf("a 401 endpoint with OAuth metadata gets OAuth with an empty client, got %#v", got)
	}
	given := &extensions.OAuthConfig{ClientID: "typed"}
	if got := s.detectMCPOAuth(ctx, "erp", "https://erp.example.test/mcp", nil, given, false); got != given {
		t.Fatalf("an OAuth block the caller gave is kept, got %#v", got)
	}
	if got := s.detectMCPOAuth(ctx, "erp", "https://erp.example.test/mcp", map[string]string{"Authorization": "Bearer x"}, nil, false); got != nil {
		t.Fatalf("a connection with its own headers is left alone, got %#v", got)
	}
	if probes != 1 {
		t.Fatalf("only the bare connection is probed, probes=%d", probes)
	}
	mcpRequiresOAuth = func(context.Context, string) bool { return false }
	if got := s.detectMCPOAuth(ctx, "open", "https://open.example.test/mcp", nil, nil, false); got != nil {
		t.Fatalf("an endpoint that does not ask for OAuth stays without it, got %#v", got)
	}
}
