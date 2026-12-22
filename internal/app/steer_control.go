package app

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

// Controls over a person's queued message: take it back, or deliver it now.
//
// A queued message is an unread bot_inbox row pointed at a working run. The
// person may withdraw it (nothing was read, so the message never happened and
// is deleted) or ask for it now: the run's tool call in flight is interrupted
// and the run reads the message at once, at the boundary that follows.

const inboxReadByWithdrawn = "withdrawn"

var (
	errNotQueued          = errors.New("message is not queued")
	errAlreadyRead        = errors.New("message was already read")
	errSteerTargetChanged = errors.New("the original run no longer accepts messages")
)

// unreadInboxRuns lists the runs that hold an unread inbox row for message id.
func (s *Store) unreadInboxRuns(conv, messageID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT parent_run FROM bot_inbox WHERE kind='user_message' AND conversation_id=? AND anchor=? AND consumed_at=''`, conv, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var runs []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		runs = append(runs, id)
	}
	return runs, rows.Err()
}

// WithdrawQueuedMessage deletes a person's message that no run has read yet and
// returns its text. errAlreadyRead when a run read it first; errNotQueued when
// it was never queued (or was dropped by Stop).
func (s *Store) WithdrawQueuedMessage(conv, messageID string) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var content string
	if err = tx.QueryRow(`SELECT content FROM messages WHERE id=? AND conversation_id=? AND role='user'`, messageID, conv).Scan(&content); err != nil {
		if err == sql.ErrNoRows {
			return "", errNotQueued
		}
		return "", err
	}
	res, err := tx.Exec(`UPDATE bot_inbox SET consumed_by_run=?,consumed_at=? WHERE kind='user_message' AND conversation_id=? AND anchor=? AND consumed_at=''`, inboxReadByWithdrawn, now(), conv, messageID)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var read int
		if err = tx.QueryRow(`SELECT COUNT(*) FROM bot_inbox WHERE kind='user_message' AND conversation_id=? AND anchor=? AND consumed_by_run NOT IN (?,?)`, conv, messageID, inboxReadByNoRun, inboxReadByWithdrawn).Scan(&read); err != nil {
			return "", err
		}
		if read > 0 {
			return "", errAlreadyRead
		}
		// A message Stop all dropped is taken back the same way (Restore).
		var dropped int
		if err = tx.QueryRow(`SELECT COUNT(*) FROM bot_inbox WHERE kind='user_message' AND conversation_id=? AND anchor=? AND consumed_by_run=?`, conv, messageID, inboxReadByNoRun).Scan(&dropped); err != nil {
			return "", err
		}
		if dropped == 0 {
			return "", errNotQueued
		}
	}
	if _, err = tx.Exec(`DELETE FROM messages WHERE id=? AND conversation_id=?`, messageID, conv); err != nil {
		return "", err
	}
	if err = insertEventTx(tx, conv, "inbox", map[string]any{"conversation_id": conv, "message_id": messageID, "state": "withdrawn"}, now()); err != nil {
		return "", err
	}
	return content, tx.Commit()
}

// routeQueuedMessage handles POST .../messages/{id}/withdraw and .../steer.
func (s *Server) routeQueuedMessage(w http.ResponseWriter, r *http.Request, c Conversation, messageID, action string) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method", "method not allowed")
		return
	}
	switch action {
	case "withdraw":
		text, err := s.store.WithdrawQueuedMessage(c.ID, messageID)
		switch {
		case errors.Is(err, errAlreadyRead):
			writeErr(w, 409, "already_read", "the run already read this message")
		case errors.Is(err, errNotQueued):
			writeErr(w, 409, "not_queued", "message is not queued")
		case err != nil:
			writeErr(w, 500, "storage", err.Error())
		default:
			writeJSON(w, 200, map[string]any{"message_id": messageID, "content": text})
		}
	case "steer":
		runs, err := s.store.unreadInboxRuns(c.ID, messageID)
		if err != nil {
			writeErr(w, 500, "storage", err.Error())
			return
		}
		if len(runs) == 0 {
			writeErr(w, 409, "already_read", "message is not waiting")
			return
		}
		interrupted := false
		for _, id := range runs {
			if x, e := s.store.GetRun(id); e == nil && x.Status == "running" {
				if s.interruptStep(id) {
					interrupted = true
				}
				s.store.wakeSteering(id)
			}
		}
		// "interrupted" reports only an explicit tool interruption. The model
		// can also yield to the same unread input without interrupting a tool.
		writeJSON(w, 200, map[string]any{"message_id": messageID, "interrupted": interrupted})
	default:
		writeErr(w, 404, "not_found", "not found")
	}
}

func queuedMessageAction(path, convID string) (messageID, action string, ok bool) {
	parts := strings.Split(strings.TrimPrefix(path, "/api/conversations/"+convID+"/"), "/")
	if len(parts) == 3 && parts[0] == "messages" && (parts[2] == "withdraw" || parts[2] == "steer") {
		return parts[1], parts[2], true
	}
	return "", "", false
}
