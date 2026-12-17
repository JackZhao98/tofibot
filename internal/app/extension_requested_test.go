package app

import (
	"context"
	"strings"
	"testing"

	"github.com/JackZhao98/tofibot/internal/provider"
)

// A change the person just asked for runs without a card; anything else still asks (owner 2026-12-16).
func TestExtensionChangeTheyAskedForNeedsNoCard(t *testing.T) {
	s, c, r, _ := extensionToolFixtureRaw(t)
	s.allowInternalMCPHosts = true
	decision := "allow"
	var seen string
	s.autoReviewProvider = &reviewStub{t: t, reply: func(_ context.Context, req *provider.ChatRequest) (*provider.ChatResponse, error) {
		seen = req.Messages[0].Content
		return &provider.ChatResponse{Content: `{"decision":"` + decision + `","reason":"r"}`}, nil
	}}
	if _, _, err := s.store.AddMessage(c.ID, "user", "", "", "把 erp 那个 MCP 删掉，重新连 https://erp.example.com/api/v2/mcp", ""); err != nil {
		t.Fatal(err)
	}
	del := extensionToolArgs{Action: "mcp_delete", Name: "erp"}
	if settle, err := s.guardExtensionChange(c, r, del); err != nil || settle == nil {
		t.Fatalf("requested delete still asked: %v", err)
	}
	if !strings.Contains(seen, "erp.example.com") || !strings.Contains(seen, `"kind":"delete"`) {
		t.Fatalf("reviewer did not get the person's words and the change: %s", seen)
	}
	decision = "confirm"
	create := extensionToolArgs{Action: "mcp_create", Name: "other", URL: "https://other.example.com/mcp"}
	if _, err := s.guardExtensionChange(c, r, create); extensionOutcomeCode(err) != "extension_change_needs_approval" {
		t.Fatalf("an unrequested change skipped the card: %v", err)
	}
	if settle, err := s.guardExtensionChange(c, r, extensionToolArgs{Action: "mcp_test", Name: "erp", TestConnection: true}); err != nil || settle == nil {
		t.Fatalf("a connection test asked for approval: %v", err)
	}
}
