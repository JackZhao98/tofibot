package app

// Public share links (contracts/share-links.md): a read-only snapshot of a conversation, frozen when it is shared and
// served at /s/<token> without sign-in. Only the person's and the Bots' text is copied (no attachments, tool calls,
// internal notes or memories). The page is rendered by the server with every character escaped; no app code runs on
// it. Revoking deletes the snapshot. In account mode the gateway keeps a token -> account index, so an unknown token is
// a 404 that starts no workspace; the token alone authorizes reading.

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const shareMaxMessages = 500

func migrateShares(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS shares(token TEXT PRIMARY KEY,conversation_id TEXT NOT NULL,title TEXT NOT NULL,snapshot TEXT NOT NULL,message_count INTEGER NOT NULL,created_at TEXT NOT NULL,
 FOREIGN KEY(conversation_id) REFERENCES conversations(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS shares_conversation ON shares(conversation_id);`)
	return err
}

type shareMessage struct {
	Role    string `json:"role"`
	Name    string `json:"name,omitempty"`
	Content string `json:"content"`
	At      string `json:"at"`
}

type shareRow struct {
	Token          string `json:"token"`
	ConversationID string `json:"conversation_id"`
	Title          string `json:"title"`
	MessageCount   int    `json:"message_count"`
	CreatedAt      string `json:"created_at"`
	Path           string `json:"path"`
}

func newShareToken() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Server) sharePath(token string) string { return "/s/" + token }

var errShareEmpty = errors.New("nothing_to_share")

// CreateShare freezes the visible text of a conversation.
func (s *Store) CreateShare(conversationID string) (shareRow, error) {
	var title string
	if err := s.db.QueryRow(`SELECT name FROM conversations WHERE id=? AND user_visible=1`, conversationID).Scan(&title); err != nil {
		return shareRow{}, err
	}
	rows, err := s.db.Query(`SELECT m.role,COALESCE(b.name,''),m.content,m.created_at FROM messages m LEFT JOIN bots b ON b.id=m.sender_bot_id
		WHERE m.conversation_id=? AND m.role IN ('user','assistant') AND m.kind IN ('', 'message') AND trim(m.content)<>''
		ORDER BY m.seq DESC LIMIT ?`, conversationID, shareMaxMessages)
	if err != nil {
		return shareRow{}, err
	}
	var list []shareMessage
	for rows.Next() {
		var m shareMessage
		if err = rows.Scan(&m.Role, &m.Name, &m.Content, &m.At); err != nil {
			rows.Close()
			return shareRow{}, err
		}
		m.Content = readReplyMarkerBody(m.Content)
		list = append(list, m)
	}
	rows.Close()
	if len(list) == 0 {
		return shareRow{}, errShareEmpty
	}
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	body, _ := json.Marshal(list)
	row := shareRow{Token: newShareToken(), ConversationID: conversationID, Title: title, MessageCount: len(list), CreatedAt: now()}
	_, err = s.db.Exec(`INSERT INTO shares(token,conversation_id,title,snapshot,message_count,created_at) VALUES(?,?,?,?,?,?)`, row.Token, row.ConversationID, row.Title, string(body), row.MessageCount, row.CreatedAt)
	return row, err
}

// readReplyMarkerBody drops the composer's leading reply marker.
func readReplyMarkerBody(content string) string {
	if loc := replyMarkerPattern.FindStringIndex(content); loc != nil {
		return strings.TrimSpace(content[loc[1]:])
	}
	return content
}

func (s *Store) Shares(conversationID string) ([]shareRow, error) {
	q := `SELECT token,conversation_id,title,message_count,created_at FROM shares`
	var args []any
	if conversationID != "" {
		q += ` WHERE conversation_id=?`
		args = append(args, conversationID)
	}
	rows, err := s.db.Query(q+` ORDER BY created_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []shareRow{}
	for rows.Next() {
		var r shareRow
		if err = rows.Scan(&r.Token, &r.ConversationID, &r.Title, &r.MessageCount, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// routeShares serves the owner side:
//
//	POST   /api/conversations/{id}/shares   201 {token,path,...}
//	GET    /api/shares[?conversation_id=]   {"shares":[...]}
//	DELETE /api/shares/{token}              204
func (s *Server) routeShares(w http.ResponseWriter, r *http.Request, path string) bool {
	switch {
	case strings.HasPrefix(path, "conversations/") && strings.HasSuffix(path, "/shares") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "conversations/"), "/shares")
		row, err := s.store.CreateShare(id)
		switch {
		case errors.Is(err, errShareEmpty):
			writeErr(w, http.StatusConflict, "nothing_to_share", "the conversation has no text to share")
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, 404, "not_found", "conversation not found")
		case err != nil:
			writeErr(w, 500, "storage", err.Error())
		default:
			if s.shareIndex != nil {
				if err = s.shareIndex(row.Token, true); err != nil {
					_, _ = s.store.db.Exec(`DELETE FROM shares WHERE token=?`, row.Token)
					writeErr(w, 500, "storage", "share not saved")
					return true
				}
			}
			row.Path = s.sharePath(row.Token)
			writeJSON(w, 201, row)
		}
		return true
	case path == "shares" && r.Method == http.MethodGet:
		list, err := s.store.Shares(r.URL.Query().Get("conversation_id"))
		if err != nil {
			writeErr(w, 500, "storage", err.Error())
			return true
		}
		for i := range list {
			list[i].Path = s.sharePath(list[i].Token)
		}
		writeJSON(w, 200, map[string]any{"shares": list})
		return true
	case strings.HasPrefix(path, "shares/") && r.Method == http.MethodDelete:
		token := strings.TrimPrefix(path, "shares/")
		_, _ = s.store.db.Exec(`DELETE FROM shares WHERE token=?`, token)
		if s.shareIndex != nil {
			_ = s.shareIndex(token, false)
		}
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}

// serveShare renders a snapshot. Unknown and revoked tokens get the same 404.
func (s *Server) serveShare(w http.ResponseWriter, r *http.Request, token string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var title, snapshot, created string
	if len(token) > 64 || s.store.db.QueryRow(`SELECT title,snapshot,created_at FROM shares WHERE token=?`, token).Scan(&title, &snapshot, &created) != nil {
		http.NotFound(w, r)
		return
	}
	var list []shareMessage
	_ = json.Unmarshal([]byte(snapshot), &list)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex,nofollow"><title>`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`</title><style>
:root{color-scheme:light dark;--bg:#f6f3ee;--fg:#1d1b18;--muted:#6f6a62;--me:#e7e1d6;--bot:#fff}
@media (prefers-color-scheme:dark){:root{--bg:#171614;--fg:#ece8e1;--muted:#a29c92;--me:#2b2925;--bot:#201f1c}}
body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.55 system-ui,-apple-system,"Segoe UI",sans-serif}
main{max-width:720px;margin:0 auto;padding:24px 16px 48px}
h1{font-size:20px;margin:0 0 4px}.meta{color:var(--muted);font-size:13px;margin:0 0 24px}
.m{margin:0 0 14px;display:flex;flex-direction:column}.m.user{align-items:flex-end}
.who{font-size:12px;color:var(--muted);margin:0 0 4px}
.b{padding:10px 14px;border-radius:14px;max-width:88%;white-space:pre-wrap;overflow-wrap:anywhere;background:var(--bot)}
.user .b{background:var(--me)}
code{font:13px ui-monospace,monospace;background:rgba(127,127,127,.15);padding:1px 4px;border-radius:4px}
a{color:inherit}
</style></head><body><main><h1>`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`</h1><p class="meta">`)
	if t, err := time.Parse(storedTimeLayout, created); err == nil {
		b.WriteString(html.EscapeString(t.UTC().Format("2006-01-02")))
	}
	b.WriteString(`</p>`)
	for _, m := range list {
		role := "bot"
		if m.Role == "user" {
			role = "user"
		}
		b.WriteString(`<section class="m ` + role + `">`)
		if role == "bot" && m.Name != "" {
			b.WriteString(`<p class="who">` + html.EscapeString(m.Name) + `</p>`)
		}
		b.WriteString(`<div class="b">` + shareMarkup(m.Content) + `</div></section>`)
	}
	b.WriteString(`</main></body></html>`)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.WriteString(w, b.String())
}

// shareToken reads /s/<token> from a path.
func shareToken(path string) (string, bool) {
	token, found := strings.CutPrefix(path, "/s/")
	if !found || token == "" || len(token) > 64 || strings.Contains(token, "/") {
		return "", false
	}
	return token, true
}

// indexShare records in the gateway's own database which account holds a token, so an anonymous request is
// answered 404 without starting any workspace unless the token exists.
func (g *AccountGateway) indexShare(token, account string, add bool) error {
	db := g.root.store.db
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS share_index(token TEXT PRIMARY KEY,account_id TEXT NOT NULL)`); err != nil {
		return err
	}
	if add {
		_, err := db.Exec(`INSERT OR REPLACE INTO share_index(token,account_id) VALUES(?,?)`, token, account)
		return err
	}
	_, err := db.Exec(`DELETE FROM share_index WHERE token=? AND account_id=?`, token, account)
	return err
}

func (g *AccountGateway) shareAccount(token string) (Account, bool) {
	var a Account
	err := g.root.store.db.QueryRow(`SELECT a.id,a.username,a.email,a.role,a.disabled,a.must_change_password,a.legacy FROM share_index i JOIN accounts a ON a.id=i.account_id WHERE i.token=? AND a.disabled=0`, token).
		Scan(&a.ID, &a.Username, &a.Email, &a.Role, &a.Disabled, &a.MustChangePassword, &a.Legacy)
	return a, err == nil
}

var (
	shareBold = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	shareCode = regexp.MustCompile("`([^`\n]+)`")
	shareLink = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^\s)]+)\)`)
)

// shareMarkup escapes the text, then draws the light markdown a chat shows: bold, inline code and http(s) links.
// The patterns run on escaped text, so nothing a message contains can become markup of its own.
func shareMarkup(content string) string {
	out := html.EscapeString(content)
	out = shareLink.ReplaceAllString(out, `<a href="$2" rel="noopener noreferrer nofollow" target="_blank">$1</a>`)
	out = shareBold.ReplaceAllString(out, `<strong>$1</strong>`)
	out = shareCode.ReplaceAllString(out, `<code>$1</code>`)
	return out
}
