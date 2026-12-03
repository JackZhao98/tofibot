package app

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestShareLinkServesAnEscapedSnapshotAndRevokes(t *testing.T) {
	srv := notifServer(t)
	bot, _ := srv.store.CreateBot("Ada", "", "model")
	conv := bot.DMConversationID
	postStoredMessage(t, srv.store, Message{ID: "u1", ConversationID: conv, Seq: 1, Role: "user", Content: "hello <script>alert(1)</script>"})
	postStoredMessage(t, srv.store, Message{ID: "a1", ConversationID: conv, Seq: 2, Role: "assistant", SenderBotID: bot.ID, Content: "first answer"})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/api/conversations/"+conv+"/shares", nil))
	if w.Code != 201 {
		t.Fatalf("create %d %s", w.Code, w.Body.String())
	}
	var row shareRow
	_ = json.Unmarshal(w.Body.Bytes(), &row)
	if row.Path != "/s/"+row.Token || row.MessageCount != 2 {
		t.Fatalf("row %+v", row)
	}
	// Later messages are not in the snapshot.
	postStoredMessage(t, srv.store, Message{ID: "a2", ConversationID: conv, Seq: 3, Role: "assistant", SenderBotID: bot.ID, Content: "written after sharing"})
	page := httptest.NewRecorder()
	srv.Handler().ServeHTTP(page, httptest.NewRequest("GET", row.Path, nil))
	body := page.Body.String()
	if page.Code != 200 || !strings.Contains(body, "first answer") || strings.Contains(body, "<script>") || !strings.Contains(body, "&lt;script&gt;") || strings.Contains(body, "written after sharing") {
		t.Fatalf("page %d %s", page.Code, body)
	}
	if !strings.Contains(page.Header().Get("Content-Security-Policy"), "default-src 'none'") || page.Header().Get("X-Robots-Tag") == "" {
		t.Fatalf("headers %v", page.Header())
	}
	del := httptest.NewRecorder()
	srv.Handler().ServeHTTP(del, httptest.NewRequest("DELETE", "/api/shares/"+row.Token, nil))
	gone := httptest.NewRecorder()
	srv.Handler().ServeHTTP(gone, httptest.NewRequest("GET", row.Path, nil))
	if gone.Code != 404 {
		t.Fatalf("revoked still served: %d", gone.Code)
	}
	if bad := httptest.NewRecorder(); true {
		srv.Handler().ServeHTTP(bad, httptest.NewRequest("GET", "/s/not-a-token", nil))
		if bad.Code != 404 {
			t.Fatalf("unknown token: %d", bad.Code)
		}
	}
}

func TestShareMarkupEscapesFirst(t *testing.T) {
	got := shareMarkup("**bold** `x<y>` [site](https://example.com/a?b=1&c=2) [bad](javascript:alert(1)) <b>raw</b>")
	for _, want := range []string{"<strong>bold</strong>", "<code>x&lt;y&gt;</code>", `<a href="https://example.com/a?b=1&amp;c=2"`, "[bad](javascript:alert(1))", "&lt;b&gt;raw&lt;/b&gt;"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
}
