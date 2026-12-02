package app

// Server-side notification events (cloud-services design 4.1, decision D78, phase 1).
//
// The question "should this make the person look" used to live only in the web
// client (ui/src/App.tsx, the 5 s conversation poll). The server now owns one
// decision point: classifyAttention. Where something is posted (or a run stops
// for a person, or the monthly spend crosses a threshold) the caller asks the
// classifier and, when it names a kind, writes one pointer row into attention in
// the same transaction. A row holds ids and a sequence number, never text: the
// content is read from the conversation API. Delivery channels, per-kind
// switches, quiet hours and read-cursor suppression come with the first channel
// (phase 2, attention_delivery.go) and read this table; nothing here sends anything.
//
// The message conditions copy the web client's rule exactly, so the web and a
// later channel agree: an assistant message, not internal, in a conversation
// the conversation list shows (visible and not archived), and not one of the
// kinds the list hides (bot_result, scheduled_task, internal). A delegation or
// scheduled-task result (forward_result) is a task_result, everything else a
// reply. Messages that were never posted (suppressed by an earlier rule) have no
// row to classify, so no second quiet rule exists here.

import (
	"database/sql"
	"fmt"
	"net/http"
	"time"
)

const (
	attentionReply      = "reply"
	attentionTaskResult = "task_result"
	attentionNeedsYou   = "needs_you"
	attentionSpendAlert = "spend_alert"
	// attentionRunFailed: a run the person can see ended failed. It follows the
	// task-result switch; no text is stored, the conversation says what happened.
	attentionRunFailed = "run_failed"
	// attentionLongRun is the detail of a reply that ended a long or background
	// run, so the notification can name the outcome.
	attentionLongRun = "long_run"
	// attentionLongRunAfter is how long a person's run works before its reply
	// counts as a long run's result.
	attentionLongRunAfter = 90 * time.Second
	// attentionAdminAlert goes to administrators only; detail names the event
	// (backup_alerts.go: a backup failure code, backup_stale, backup_recovered,
	// verify_<code>). No conversation, no text stored.
	attentionAdminAlert = "admin_alert"

	// detail values of a spend_alert.
	attentionSpendWarning = "spend_warning"
	attentionSpendCap     = "spend_cap"

	attentionKeepDays     = 30
	attentionDefaultLimit = 50
	attentionMaxLimit     = 200
)

// The signal sources the classifier understands.
const (
	attentionFromMessage = "message"
	attentionFromRun     = "run_status"
	attentionFromSpend   = "spend"
)

// attentionSignal is the one input of the classifier. Only the fields of the
// chosen Source are read.
type attentionSignal struct {
	Source string
	// Message source: the stored message and what the conversation list knows about it.
	Role, Kind string
	Internal   bool // the message belongs to a delegated run that started in another conversation
	Listed     bool // the conversation is visible to the person and not archived
	// Run source: the status the run just entered.
	RunStatus string
	// Spend source: whole percent of the monthly limit reached.
	SpendPercent int
}

// classifyAttention returns the notification kind for a signal, or "" when the
// person need not be told.
func classifyAttention(sig attentionSignal) string {
	switch sig.Source {
	case attentionFromMessage:
		if sig.Role != "assistant" || sig.Internal || !sig.Listed {
			return ""
		}
		switch sig.Kind {
		case messageKindBotResult, "scheduled_task", messageKindInternal:
			// Private anchors and run-internal text: the conversation list never shows them.
			return ""
		case "forward_result":
			return attentionTaskResult
		}
		return attentionReply
	case attentionFromRun:
		if sig.RunStatus == runWaiting {
			return attentionNeedsYou
		}
		if sig.RunStatus == "failed" {
			return attentionRunFailed
		}
	case attentionFromSpend:
		if sig.SpendPercent >= spendAlertPercent {
			return attentionSpendAlert
		}
	}
	return ""
}

// migrateAttention creates the pointer table. AUTOINCREMENT keeps ids rising
// after retention empties the table, so a client cursor never points past a
// reused id. The primary key serves "rows after id"; the time index serves
// retention.
func migrateAttention(db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("database is required")
	}
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS attention(
id INTEGER PRIMARY KEY AUTOINCREMENT,
kind TEXT NOT NULL,
conversation_id TEXT,
bot_id TEXT,
message_seq INTEGER,
detail TEXT,
created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS attention_created ON attention(created_at);`)
	return err
}

// recordAttentionTx writes one row. It must run in the transaction of the
// change it describes. detail names a sub-case where the kind has several
// (spend_alert); it is empty (stored NULL) otherwise. There is no live signal
// in phase 1: clients read GET /api/notifications, phase 2 adds delivery.
func recordAttentionTx(tx *sql.Tx, kind, conversationID, botID string, messageSeq *int64, detail string) error {
	var seq any
	if messageSeq != nil && *messageSeq > 0 {
		seq = *messageSeq
	}
	_, err := tx.Exec(`INSERT INTO attention(kind,conversation_id,bot_id,message_seq,detail,created_at) VALUES(?,?,?,?,?,?)`,
		kind, nullString(conversationID), nullString(botID), seq, nullString(detail), now())
	return err
}

// recordMessageAttentionTx classifies a message that was just inserted and
// records its row. Callers invoke it right after the INSERT INTO messages.
func recordMessageAttentionTx(tx *sql.Tx, m Message) error {
	return recordMessageAttentionDetailTx(tx, m, false)
}

// recordMessageAttentionDetailTx is recordMessageAttentionTx; final marks the
// message that closes its run (finishRunOpts), the only one that may carry the
// long-run detail: notes and segments in the middle of a run are not outcomes.
func recordMessageAttentionDetailTx(tx *sql.Tx, m Message, final bool) error {
	if m.Role != "assistant" {
		return nil
	}
	var visible, archived, internal int
	// The internal test is the conversation list's own (ListConversations): a
	// message of a run that started in another conversation, except a user_message.
	err := tx.QueryRow(`SELECT c.user_visible, c.archived,
		CASE WHEN ?1='user_message' THEN 0 WHEN ?2<>'' AND EXISTS(SELECT 1 FROM runs r WHERE r.id=?2 AND r.origin_conversation_id<>c.id) THEN 1 ELSE 0 END
		FROM conversations c WHERE c.id=?3`, m.Kind, m.RunID, m.ConversationID).Scan(&visible, &archived, &internal)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	kind := classifyAttention(attentionSignal{Source: attentionFromMessage, Role: m.Role, Kind: m.Kind, Internal: internal != 0, Listed: visible != 0 && archived == 0})
	if kind == "" {
		return nil
	}
	seq := m.Seq
	detail := ""
	if final && kind == attentionReply && m.RunID != "" {
		var runKind, created string
		if tx.QueryRow(`SELECT kind,created_at FROM runs WHERE id=?`, m.RunID).Scan(&runKind, &created) == nil &&
			(runKind == runKindSchedule || time.Since(parseAttentionTime(created)) >= attentionLongRunAfter) {
			detail = attentionLongRun
		}
	}
	return recordAttentionTx(tx, kind, m.ConversationID, m.SenderBotID, &seq, detail)
}

// recordRunFailedTx records that a run a person can see ended failed. SetRunStatus
// calls it in the transaction that fails the run. Delegated runs that started in
// another conversation, and hidden or archived conversations, notify nobody.
func recordRunFailedTx(tx *sql.Tx, runID string) error {
	var conv, bot, kind string
	var visible, archived, internal int
	err := tx.QueryRow(`SELECT r.conversation_id,r.bot_id,r.kind,c.user_visible,c.archived,
		CASE WHEN r.origin_conversation_id<>'' AND r.origin_conversation_id<>c.id THEN 1 ELSE 0 END
		FROM runs r JOIN conversations c ON c.id=r.conversation_id WHERE r.id=?`, runID).Scan(&conv, &bot, &kind, &visible, &archived, &internal)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if visible == 0 || archived != 0 || internal != 0 {
		return nil
	}
	// Only runs the person asked for or scheduled: triage and group turns that
	// another member may take over are not the person's failures.
	switch kind {
	case runKindTriage, runKindFollowup, runKindGroupMention, runKindGroupChat:
		return nil
	}
	if classifyAttention(attentionSignal{Source: attentionFromRun, RunStatus: "failed"}) == "" {
		return nil
	}
	// The row points at the conversation's newest message, so reading the
	// conversation (the read cursor) takes the notification back.
	var seq int64
	if err = tx.QueryRow(`SELECT COALESCE(MAX(seq),0) FROM messages WHERE conversation_id=?`, conv).Scan(&seq); err != nil {
		return err
	}
	return recordAttentionTx(tx, attentionRunFailed, conv, bot, &seq, "")
}

// recordNeedsYouTx records that a person is needed for the question a run just
// stopped on. SaveInputContinuation calls it in the transaction that puts the
// run to waiting, and it records only when all of these hold, so each wait
// writes one row:
//   - the run is waiting on this question (run_input_waits, state waiting);
//   - the question is still pending (an answered, cancelled or expired card needs nobody);
//   - no automatic review is still deciding it. A non-shadow review in auto mode
//     blocks the gate until its verdict, so a run only stops on a card the
//     reviewer sent to a person (human_required and the other pending outcomes);
//     an approved card is answered and a denied one is cancelled, and neither
//     needs a person. Ask mode, plain question cards and shadow mode (the
//     reviewer only advises, a person always decides) have no deciding review.
func recordNeedsYouTx(tx *sql.Tx, runID, questionID string) error {
	var r Run
	err := tx.QueryRow(`SELECT r.conversation_id,r.bot_id,r.status FROM runs r
		JOIN run_input_waits w ON w.run_id=r.id AND w.state='waiting' AND w.question_id=?
		JOIN questions q ON q.id=w.question_id AND q.status=?
		WHERE r.id=? AND NOT EXISTS(SELECT 1 FROM mcp_auto_reviews a WHERE a.question_id=q.id AND a.status='reviewing' AND a.mode<>'shadow')`,
		questionID, questionPending, runID).Scan(&r.ConversationID, &r.BotID, &r.Status)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	kind := classifyAttention(attentionSignal{Source: attentionFromRun, RunStatus: r.Status})
	if kind == "" {
		return nil
	}
	return recordAttentionTx(tx, kind, r.ConversationID, r.BotID, nil, "")
}

// AttentionRow is one notification event as the API serves it: pointers only.
type AttentionRow struct {
	ID             int64  `json:"id"`
	Kind           string `json:"kind"`
	Detail         string `json:"detail"`
	ConversationID string `json:"conversation_id,omitempty"`
	BotID          string `json:"bot_id,omitempty"`
	MessageSeq     *int64 `json:"message_seq"`
	CreatedAt      string `json:"created_at"`
}

// attentionAfter returns rows with id > after, oldest first, at most limit.
func (s *Store) attentionAfter(after int64, limit int) ([]AttentionRow, error) {
	rows, err := s.db.Query(`SELECT id,kind,COALESCE(detail,''),COALESCE(conversation_id,''),COALESCE(bot_id,''),message_seq,created_at FROM attention WHERE id>? ORDER BY id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AttentionRow, 0, limit)
	for rows.Next() {
		var row AttentionRow
		var seq sql.NullInt64
		if err := rows.Scan(&row.ID, &row.Kind, &row.Detail, &row.ConversationID, &row.BotID, &seq, &row.CreatedAt); err != nil {
			return nil, err
		}
		if seq.Valid {
			v := seq.Int64
			row.MessageSeq = &v
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// pruneAttention deletes rows older than the retention window.
func (s *Store) pruneAttention(at time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM attention WHERE created_at < ?`, stampTime(at.Add(-attentionKeepDays*24*time.Hour)))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// runAttentionRetention rides the daily retention pass of the wait sweeper.
func (s *Server) runAttentionRetention(at time.Time) {
	if _, err := s.store.pruneAttention(at); err != nil {
		logTaskError("attention retention", err)
	}
}

// routeNotifications serves GET /api/notifications. Without view it is the
// phase 1 answer, pointer rows after a cursor; view=delivery is the phase 2
// view (attention_delivery.go). The answer holds pointers and, in the delivery
// view, a title and a preview read at request time; nothing is stored.
func (s *Server) routeNotifications(w http.ResponseWriter, r *http.Request, path string) bool {
	if path != "notifications" {
		return false
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
		return true
	}
	s.serveNotifications(w, r)
	return true
}
