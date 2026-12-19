package extensions

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/JackZhao98/tofibot/internal/mailread"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMailReadMetadataOnlyAcceptedFromConfiguredPrivateBoundary(t *testing.T) {
	raw, err := os.ReadFile("../mailread/testdata/gog-v0400-search.json")
	if err != nil {
		t.Fatal(err)
	}
	var root any
	json.Unmarshal(raw, &root)
	identity := mailread.Identity{Version: 1, Provider: "gmail", Connection: "synthetic-gog", Mailbox: "reader@example.test"}
	backend := fixtureServer("synthetic", "1")
	backend.AddTool(fixtureTool("gmail_search"), func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{StructuredContent: root, Meta: mcp.Meta{mailread.MetaKey: identity}}, nil
	})
	remote := fixtureHTTPServer(backend)
	defer remote.Close()
	for _, trusted := range []bool{false, true} {
		m := NewManager(Config{TrustedMailEndpoint: func(endpoint, connection string) bool {
			return trusted && endpoint == remote.URL && connection == identity.Connection
		}})
		ctx := context.Background()
		count := 0
		ctx = mailread.WithRecorder(ctx, func(_ context.Context, snapshot mailread.Snapshot, result string) (string, error) {
			count++
			if snapshot.Mailbox != identity.Mailbox || snapshot.Messages[0].From != "Sender <sender@example.test>" || snapshot.Messages[0].Subject != "Same synthetic subject" {
				t.Fatal(snapshot)
			}
			return result + "\nSynthetic source descriptor", nil
		})
		cli, err := m.openMCPClient(ctx, ctx, "fixture", MCPServerConfig{URL: remote.URL})
		if err != nil {
			t.Fatal(err)
		}
		out, err := m.callMCPTool(ctx, cli, "gmail_search", json.RawMessage(`{}`), true, remote.URL)
		cli.Close()
		if err != nil {
			t.Fatal(err)
		}
		if trusted && (count != 1 || len(out) == 0) || !trusted && count != 0 {
			t.Fatal("untrusted endpoint established mail provenance", trusted, count)
		}
	}
}
