package app

// Edit and resend, regenerate (contract contracts/message-revise.md).
//
// Only the newest exchange of a direct chat can be revised, and only when its
// run family is finished and did nothing outside the conversation: every tool
// call is on revisableTools (read-only) and the runs left no memory. Anything
// else is refused with a named reason; a new message is the way forward, so a
// revision never repeats an email, a schedule or a purchase.
//
// The superseded rows leave `messages` for `superseded_messages`. That is the
// one choke point: the ~130 readers of `messages` (context, summaries, search
// and its FTS index, attention, follow-ups, review evidence) never see them,
// and only the revisions route reads them back.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

// revisableTools are the tools whose calls leave no trace outside the conversation.
var revisableTools = map[string]bool{
	"get_context_usage": true, "search_history": true, "inspect_recent_runs": true, "read_workspace_activity": true, "list_computers": true, "list_bots": true,
	"list_skills": true, "list_mcp_servers": true, "search_mcp_tools": true, "search_mcp_catalog": true, "workflow_guide": true,
	"read_workflow_guide": true, "computer_help": true, "workspace_capabilities": true, "read_skill": true, "read_skill_file": true,
	"web_search": true, "web_fetch": true, "manual": true, "update_plan": true, "extension_status": true, "google_drive_read": true,
	// Posting into this chat. A Bot woken by it runs as a child run, which the family walk checks on its own.
	"send_message": true, "say": true, "display_content": true, "react_to_message": true,
}

const (
	reviseEdited      = "edited"
	reviseRegenerated = "regenerated"
)

var (
	errReviseNotDM      = errors.New("not_direct_chat")
	errReviseNotLatest  = errors.New("not_latest")
	errReviseRunActive  = errors.New("run_active")
	errReviseHasEffects = errors.New("has_effects")
	errReviseNothing    = errors.New("nothing_to_revise")
)

func migrateMessageRevise(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS superseded_messages(
 id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL, seq INTEGER NOT NULL, role TEXT NOT NULL, kind TEXT NOT NULL DEFAULT '',
 sender_bot_id TEXT, run_id TEXT, content TEXT NOT NULL, created_at TEXT NOT NULL,
 reason TEXT NOT NULL, revision_id TEXT NOT NULL, replaced_by TEXT NOT NULL DEFAULT '', superseded_at TEXT NOT NULL,
 FOREIGN KEY(conversation_id) REFERENCES conversations(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS superseded_messages_conversation ON superseded_messages(conversation_id,superseded_at);`)
	return err
}

type reviseCheck struct {
	MessageID  string `json:"message_id,omitempty"`
	Edit       string `json:"edit"`       // "ok" or a reason code
	Regenerate string `json:"regenerate"` // "ok" or a reason code
}

// latestExchangeTx finds the newest user message of a direct chat and checks its run family.
func latestExchangeTx(tx *sql.Tx, conv string) (msgID string, seq int64, runs []string, err error) {
	var kind string
	if err = tx.QueryRow(`SELECT kind FROM conversations WHERE id=?`, conv).Scan(&kind); err != nil {
		return
	}
	if kind != "dm" {
		err = errReviseNotDM
		return
	}
	if err = tx.QueryRow(`SELECT id,seq FROM messages WHERE conversation_id=? AND role='user' ORDER BY seq DESC LIMIT 1`, conv).Scan(&msgID, &seq); err == sql.ErrNoRows {
		err = errReviseNothing
		return
	} else if err != nil {
		return
	}
	// The family: runs this message triggered, runs whose messages sit in the exchange (bot-to-bot turns), and every
	// descendant of those through parent_run_id.
	family := map[string]bool{}
	queue := []string{}
	add := func(q string, args ...any) error {
		rows, qerr := tx.Query(q, args...)
		if qerr != nil {
			return qerr
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if e := rows.Scan(&id); e != nil {
				return e
			}
			if !family[id] {
				family[id] = true
				queue = append(queue, id)
			}
		}
		return rows.Err()
	}
	if err = add(`SELECT id FROM runs WHERE conversation_id=? AND trigger_message_id=?`, conv, msgID); err != nil {
		return
	}
	if err = add(`SELECT DISTINCT run_id FROM messages WHERE conversation_id=? AND seq>=? AND run_id IS NOT NULL AND run_id<>''`, conv, seq); err != nil {
		return
	}
	for i := 0; i < len(queue); i++ {
		if err = add(`SELECT id FROM runs WHERE parent_run_id=?`, queue[i]); err != nil {
			return
		}
	}
	active := false
	for _, id := range queue {
		var status string
		if e := tx.QueryRow(`SELECT status FROM runs WHERE id=?`, id).Scan(&status); e != nil {
			continue
		}
		switch status {
		case "completed", "done", "failed", "interrupted", "cancelled":
		default:
			active = true
		}
		runs = append(runs, id)
	}
	if active {
		err = errReviseRunActive
	}
	return
}

// familyEffectsTx reports whether the runs did anything outside the conversation.
func familyEffectsTx(tx *sql.Tx, conv string, runs []string) error {
	for _, run := range runs {
		rows, err := tx.Query(`SELECT name FROM tool_activities WHERE run_id=?`, run)
		if err != nil {
			return err
		}
		for rows.Next() {
			var name string
			if err = rows.Scan(&name); err != nil {
				rows.Close()
				return err
			}
			if !revisableTools[name] {
				rows.Close()
				return errReviseHasEffects
			}
		}
		rows.Close()
		var n int
		if err = tx.QueryRow(`SELECT (SELECT COUNT(*) FROM memories WHERE source_run_id=?)+(SELECT COUNT(*) FROM runs WHERE id=? AND conversation_id<>?)`, run, run, conv).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return errReviseHasEffects
		}
	}
	return nil
}

func reasonCode(err error) string {
	for _, known := range []error{errReviseNotDM, errReviseNotLatest, errReviseRunActive, errReviseHasEffects, errReviseNothing} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return "unavailable"
}

func (s *Store) reviseCheck(conv string) (reviseCheck, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return reviseCheck{}, err
	}
	defer tx.Rollback()
	msgID, _, runs, err := latestExchangeTx(tx, conv)
	out := reviseCheck{MessageID: msgID}
	if err == nil {
		err = familyEffectsTx(tx, conv, runs)
	}
	if err != nil {
		if code := reasonCode(err); code != "unavailable" {
			out.Edit, out.Regenerate = code, code
			if msgID == "" {
				out.MessageID = ""
			}
			return out, nil
		}
		return reviseCheck{}, err
	}
	out.Edit, out.Regenerate = "ok", "ok"
	if len(runs) == 0 {
		out.Regenerate = errReviseNothing.Error()
	}
	return out, nil
}

// supersedeTx moves rows into superseded_messages and tells clients they are gone.
func supersedeTx(tx *sql.Tx, conv string, where string, args []any, reason, revision, replacedBy string) (int, error) {
	at := now()
	q := `SELECT id,seq,role,kind,sender_bot_id,run_id,content,created_at FROM messages WHERE conversation_id=? AND ` + where
	rows, err := tx.Query(q, append([]any{conv}, args...)...)
	if err != nil {
		return 0, err
	}
	type row struct {
		id, role, kind, content, created string
		seq                              int64
		sender, run                      sql.NullString
	}
	var list []row
	for rows.Next() {
		var r row
		if err = rows.Scan(&r.id, &r.seq, &r.role, &r.kind, &r.sender, &r.run, &r.content, &r.created); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, r)
	}
	rows.Close()
	for _, r := range list {
		if _, err = tx.Exec(`INSERT INTO superseded_messages(id,conversation_id,seq,role,kind,sender_bot_id,run_id,content,created_at,reason,revision_id,replaced_by,superseded_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			r.id, conv, r.seq, r.role, r.kind, r.sender, r.run, r.content, r.created, reason, revision, replacedBy, at); err != nil {
			return 0, err
		}
		if _, err = tx.Exec(`DELETE FROM messages WHERE id=? AND conversation_id=?`, r.id, conv); err != nil {
			return 0, err
		}
		if err = insertEventTx(tx, conv, "inbox", map[string]any{"conversation_id": conv, "message_id": r.id, "state": "withdrawn"}, at); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

// beginEdit supersedes the newest exchange. The caller then posts the new text through the ordinary ingress, so the
// new message gets every rule a sent message gets (attachments, routing, tasks).
func (s *Store) beginEdit(conv, messageID string) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	latest, seq, runs, err := latestExchangeTx(tx, conv)
	if err != nil {
		return "", err
	}
	if latest != messageID {
		return "", errReviseNotLatest
	}
	if err = familyEffectsTx(tx, conv, runs); err != nil {
		return "", err
	}
	revision := uuid.NewString()
	if _, err = supersedeTx(tx, conv, `seq>=?`, []any{seq}, reviseEdited, revision, ""); err != nil {
		return "", err
	}
	return revision, tx.Commit()
}

// finishEdit points the revision at the message that replaced it.
func (s *Store) finishEdit(revision, newMessageID string) {
	_, _ = s.db.Exec(`UPDATE superseded_messages SET replaced_by=? WHERE revision_id=?`, newMessageID, revision)
}

// Regenerate supersedes the answer to the newest user message and queues a new run for the same message.
func (s *Store) Regenerate(conv string) (Run, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	msgID, seq, runs, err := latestExchangeTx(tx, conv)
	if err != nil {
		return Run{}, err
	}
	if len(runs) == 0 {
		return Run{}, errReviseNothing
	}
	if err = familyEffectsTx(tx, conv, runs); err != nil {
		return Run{}, err
	}
	// The leaf of the family carries the model and kind forward.
	old, err := scanRun(tx.QueryRow(`SELECT id,conversation_id,bot_id,status,error,parent_run_id,model,kind,origin_conversation_id,trigger_message_id,queue_seq,created_at,updated_at FROM runs WHERE conversation_id=? AND trigger_message_id=? ORDER BY created_at DESC, queue_seq DESC LIMIT 1`, conv, msgID))
	if err != nil {
		return Run{}, err
	}
	if err = requireConversationActiveTx(tx, conv); err != nil {
		return Run{}, err
	}
	if err = requireActiveMemberTx(tx, conv, old.BotID); err != nil {
		return Run{}, err
	}
	var model string
	_ = tx.QueryRow(`SELECT model FROM bots WHERE id=?`, old.BotID).Scan(&model)
	if model == "" {
		model = old.Model
	}
	if _, err = supersedeTx(tx, conv, `seq>?`, []any{seq}, reviseRegenerated, uuid.NewString(), msgID); err != nil {
		return Run{}, err
	}
	t := now()
	var queueSeq int64
	_ = tx.QueryRow(`SELECT COALESCE(MAX(queue_seq),0)+1 FROM runs WHERE conversation_id=?`, conv).Scan(&queueSeq)
	r := Run{ID: uuid.NewString(), ConversationID: conv, BotID: old.BotID, Status: "queued", ParentRunID: old.ID, Model: model, Kind: old.Kind, OriginConversationID: old.OriginConversationID, TriggerMessageID: msgID, QueueSeq: queueSeq, CreatedAt: t, UpdatedAt: t}
	if _, err = tx.Exec(`INSERT INTO runs(id,conversation_id,bot_id,status,parent_run_id,model,kind,origin_conversation_id,trigger_message_id,queue_seq,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, r.ID, r.ConversationID, r.BotID, r.Status, r.ParentRunID, r.Model, r.Kind, r.OriginConversationID, r.TriggerMessageID, queueSeq, t, t); err != nil {
		return Run{}, err
	}
	b, _ := json.Marshal(r)
	if _, err = tx.Exec(`INSERT INTO events(conversation_id,type,data,created_at) VALUES(?,?,?,?)`, conv, "run", string(b), t); err != nil {
		return Run{}, err
	}
	return r, tx.Commit()
}

type supersededMessage struct {
	ID          string `json:"id"`
	Seq         int64  `json:"seq"`
	Role        string `json:"role"`
	SenderBotID string `json:"sender_bot_id,omitempty"`
	Content     string `json:"content"`
	CreatedAt   string `json:"created_at"`
}

type revision struct {
	ID           string              `json:"id"`
	Reason       string              `json:"reason"`
	ReplacedBy   string              `json:"replaced_by"`
	SupersededAt string              `json:"superseded_at"`
	Messages     []supersededMessage `json:"messages"`
}

// Revisions returns earlier versions, oldest first, each with the message that replaced it (the new user message
// after an edit, the user message whose answer was regenerated).
func (s *Store) Revisions(conv string) ([]revision, error) {
	rows, err := s.db.Query(`SELECT revision_id,reason,replaced_by,superseded_at,id,seq,role,COALESCE(sender_bot_id,''),content,created_at FROM superseded_messages
		WHERE conversation_id=? AND kind NOT IN ('progress','segment','internal') ORDER BY superseded_at, seq`, conv)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []revision{}
	index := map[string]int{}
	for rows.Next() {
		var rv revision
		var m supersededMessage
		if err = rows.Scan(&rv.ID, &rv.Reason, &rv.ReplacedBy, &rv.SupersededAt, &m.ID, &m.Seq, &m.Role, &m.SenderBotID, &m.Content, &m.CreatedAt); err != nil {
			return nil, err
		}
		i, ok := index[rv.ID]
		if !ok {
			i = len(out)
			index[rv.ID] = i
			out = append(out, rv)
		}
		out[i].Messages = append(out[i].Messages, m)
	}
	return out, rows.Err()
}

func writeReviseErr(w http.ResponseWriter, err error) {
	code := reasonCode(err)
	if code == "unavailable" {
		writeErr(w, 500, "storage", err.Error())
		return
	}
	writeErr(w, http.StatusConflict, code, "this exchange cannot be revised")
}

// routeRevise serves:
//
//	GET  /api/conversations/{id}/revise                 {"message_id","edit","regenerate"}: "ok" or a reason code
//	GET  /api/conversations/{id}/revisions              {"revisions":[...]}
//	POST /api/conversations/{id}/regenerate             201 {run}
//	POST /api/conversations/{id}/messages/{mid}/edit    {"content","client_message_id"} -> the ordinary send answer
func (s *Server) routeRevise(w http.ResponseWriter, r *http.Request, c Conversation) bool {
	rest := strings.TrimPrefix(r.URL.Path, "/api/conversations/"+c.ID+"/")
	switch {
	case rest == "revise" && r.Method == http.MethodGet:
		out, err := s.store.reviseCheck(c.ID)
		if err != nil {
			writeErr(w, 500, "storage", err.Error())
			return true
		}
		writeJSON(w, 200, out)
	case rest == "revisions" && r.Method == http.MethodGet:
		list, err := s.store.Revisions(c.ID)
		if err != nil {
			writeErr(w, 500, "storage", err.Error())
			return true
		}
		writeJSON(w, 200, map[string]any{"revisions": list})
	case rest == "regenerate" && r.Method == http.MethodPost:
		if !s.modelConfigured() {
			writeErr(w, 503, "model_unconfigured", "model is not configured")
			return true
		}
		run, err := s.store.Regenerate(c.ID)
		if err != nil {
			writeReviseErr(w, err)
			return true
		}
		s.enqueue(c, run)
		writeJSON(w, 201, run)
	case strings.HasPrefix(rest, "messages/") && strings.HasSuffix(rest, "/edit") && r.Method == http.MethodPost:
		mid := strings.TrimSuffix(strings.TrimPrefix(rest, "messages/"), "/edit")
		if !s.modelConfigured() {
			writeErr(w, 503, "model_unconfigured", "model is not configured")
			return true
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeErr(w, 400, "bad_json", "invalid body")
			return true
		}
		var in struct {
			Content         string `json:"content"`
			ClientMessageID string `json:"client_message_id"`
			Mode            string `json:"mode"`
		}
		// Check what the send path would reject before anything moves.
		if json.Unmarshal(body, &in) != nil || strings.TrimSpace(in.Content) == "" || in.ClientMessageID == "" || !validMessageMode(in.Mode) {
			writeErr(w, 400, "invalid_request", "content and client_message_id are required")
			return true
		}
		revision, err := s.store.beginEdit(c.ID, mid)
		if err != nil {
			writeReviseErr(w, err)
			return true
		}
		// Post the new text through the ordinary send path.
		rec := &captureWriter{ResponseWriter: w}
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/api/conversations/" + c.ID + "/messages"
		r2.Body = io.NopCloser(strings.NewReader(string(body)))
		s.postMessage(rec, r2, c)
		if id := rec.messageID(); id != "" {
			s.store.finishEdit(revision, id)
		} else {
			// The send was refused: the edited exchange comes back as it was.
			s.store.restoreRevision(c.ID, revision)
		}
	default:
		return false
	}
	return true
}

// captureWriter passes the send answer through and remembers the new message id.
type captureWriter struct {
	http.ResponseWriter
	buf []byte
}

func (c *captureWriter) Write(b []byte) (int, error) {
	c.buf = append(c.buf, b...)
	return c.ResponseWriter.Write(b)
}

func (c *captureWriter) messageID() string {
	var out struct {
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(c.buf, &out)
	return out.Message.ID
}

// restoreRevision moves a revision's rows back into messages (an edit whose new message was refused).
func (s *Store) restoreRevision(conv, revision string) {
	tx, err := s.db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT OR IGNORE INTO messages(id,conversation_id,seq,role,kind,sender_bot_id,run_id,content,created_at)
		SELECT id,conversation_id,seq,role,kind,sender_bot_id,run_id,content,created_at FROM superseded_messages WHERE conversation_id=? AND revision_id=?`, conv, revision); err != nil {
		return
	}
	if _, err = tx.Exec(`DELETE FROM superseded_messages WHERE conversation_id=? AND revision_id=?`, conv, revision); err != nil {
		return
	}
	if err = insertEventTx(tx, conv, "revision", map[string]any{"conversation_id": conv, "restored": revision}, now()); err != nil {
		return
	}
	_ = tx.Commit()
}
