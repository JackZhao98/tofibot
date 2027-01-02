package app

// Commitment ledger: the middle task layer. A task checklist tracks steps
// inside one run; a commitment is a cross-session promise or open thread the
// Bot (or the person) is carrying — "check the download in 15 minutes",
// "ask about the NAS path", "frontier install on Jan 6". The Bot records,
// updates and closes commitments with commitment_update; open ones are
// injected into context so the Bot can recap them at the right moment
// instead of forgetting between sessions. Unlike follow-up open loops
// (shadow-mode proactive nudges), commitments are explicit, Bot-managed and
// visible through GET /api/commitments.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	commitmentOpen    = "open"
	commitmentDone    = "done"
	commitmentDropped = "dropped"

	maxCommitmentTitleRunes  = 140
	maxCommitmentDetailRunes = 1000
	maxOpenCommitments       = 50
	commitmentContextLimit   = 10
)

func migrateCommitments(db *sql.DB) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS commitments(
  id TEXT PRIMARY KEY,
  bot_id TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
  conversation_id TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  detail TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'open' CHECK(status IN ('open','done','dropped')),
  next_followup_at TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  closed_at TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS commitments_open ON commitments(bot_id,status,next_followup_at,created_at);`)
	return err
}

type Commitment struct {
	ID             string `json:"id"`
	BotID          string `json:"bot_id"`
	ConversationID string `json:"conversation_id,omitempty"`
	Title          string `json:"title"`
	Detail         string `json:"detail,omitempty"`
	Status         string `json:"status"`
	NextFollowupAt string `json:"next_followup_at,omitempty"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
	ClosedAt       string `json:"closed_at,omitempty"`
}

func cleanCommitmentTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" || utf8.RuneCountInString(title) > maxCommitmentTitleRunes {
		return "", fmt.Errorf("title needs 1-%d characters", maxCommitmentTitleRunes)
	}
	return title, nil
}

func cleanCommitmentDetail(detail string) (string, error) {
	detail = strings.TrimSpace(detail)
	if utf8.RuneCountInString(detail) > maxCommitmentDetailRunes {
		return "", fmt.Errorf("detail holds at most %d characters", maxCommitmentDetailRunes)
	}
	return detail, nil
}

// cleanFollowupAt accepts an RFC 3339 time or empty (no scheduled follow-up)
// and stores it in the fixed-width layout so lexical order is time order.
func cleanFollowupAt(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return "", errors.New("next_followup_at must be an RFC 3339 time")
	}
	return stampTime(t), nil
}

func (s *Store) addCommitment(botID, conversationID, title, detail, nextFollowupAt string) (Commitment, error) {
	var open int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM commitments WHERE bot_id=? AND status='open'`, botID).Scan(&open); err != nil {
		return Commitment{}, err
	}
	if open >= maxOpenCommitments {
		return Commitment{}, fmt.Errorf("at most %d open commitments; close some first", maxOpenCommitments)
	}
	ts := now()
	c := Commitment{ID: uuid.NewString(), BotID: botID, ConversationID: conversationID,
		Title: title, Detail: detail, Status: commitmentOpen, NextFollowupAt: nextFollowupAt,
		CreatedAt: ts, UpdatedAt: ts}
	_, err := s.db.Exec(`INSERT INTO commitments(id,bot_id,conversation_id,title,detail,status,next_followup_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		c.ID, c.BotID, c.ConversationID, c.Title, c.Detail, c.Status, c.NextFollowupAt, c.CreatedAt, c.UpdatedAt)
	return c, err
}

func scanCommitment(rows interface{ Scan(...any) error }) (Commitment, error) {
	var c Commitment
	err := rows.Scan(&c.ID, &c.BotID, &c.ConversationID, &c.Title, &c.Detail, &c.Status,
		&c.NextFollowupAt, &c.CreatedAt, &c.UpdatedAt, &c.ClosedAt)
	return c, err
}

const commitmentColumns = `id,bot_id,conversation_id,title,detail,status,next_followup_at,created_at,updated_at,closed_at`

func (s *Store) listCommitments(botID string, includeClosed bool, limit int) ([]Commitment, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	query := `SELECT ` + commitmentColumns + ` FROM commitments WHERE bot_id=?`
	if !includeClosed {
		query += ` AND status='open'`
	}
	// Open first, then earliest follow-up (empty last), then oldest.
	query += ` ORDER BY (status<>'open'), (next_followup_at=''), next_followup_at, created_at LIMIT ?`
	rows, err := s.db.Query(query, botID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Commitment{}
	for rows.Next() {
		c, err := scanCommitment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) updateCommitment(botID, id string, title, detail, nextFollowupAt *string) (Commitment, error) {
	sets := []string{"updated_at=?"}
	args := []any{now()}
	if title != nil {
		sets = append(sets, "title=?")
		args = append(args, *title)
	}
	if detail != nil {
		sets = append(sets, "detail=?")
		args = append(args, *detail)
	}
	if nextFollowupAt != nil {
		sets = append(sets, "next_followup_at=?")
		args = append(args, *nextFollowupAt)
	}
	args = append(args, id, botID)
	res, err := s.db.Exec(`UPDATE commitments SET `+strings.Join(sets, ",")+` WHERE id=? AND bot_id=? AND status='open'`, args...)
	if err != nil {
		return Commitment{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Commitment{}, errors.New("no open commitment with that id")
	}
	return s.getCommitment(botID, id)
}

func (s *Store) closeCommitment(botID, id, status string) (Commitment, error) {
	if status != commitmentDone && status != commitmentDropped {
		return Commitment{}, errors.New("close status must be done or dropped")
	}
	ts := now()
	res, err := s.db.Exec(`UPDATE commitments SET status=?,closed_at=?,updated_at=? WHERE id=? AND bot_id=? AND status='open'`,
		status, ts, ts, id, botID)
	if err != nil {
		return Commitment{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Commitment{}, errors.New("no open commitment with that id")
	}
	return s.getCommitment(botID, id)
}

func (s *Store) getCommitment(botID, id string) (Commitment, error) {
	return scanCommitment(s.db.QueryRow(`SELECT `+commitmentColumns+` FROM commitments WHERE id=? AND bot_id=?`, id, botID))
}

// commitmentsContext is the recap block: open commitments, due ones first,
// capped so a long ledger cannot crowd out the conversation.
func (s *Store) commitmentsContext(botID string) string {
	open, err := s.listCommitments(botID, false, commitmentContextLimit+1)
	if err != nil || len(open) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("[open commitments]\nPromises and open threads you are carrying across sessions. Recap one when it becomes relevant, act when its follow-up time arrives, and close it with commitment_update when it is done or no longer applies. Do not recite the whole list unprompted.\n")
	shown := open
	if len(shown) > commitmentContextLimit {
		shown = shown[:commitmentContextLimit]
	}
	for _, c := range shown {
		b.WriteString("- " + c.Title + " (id=" + c.ID)
		if c.NextFollowupAt != "" {
			b.WriteString(", follow up " + c.NextFollowupAt)
		}
		b.WriteString(")")
		if c.Detail != "" {
			b.WriteString(": " + c.Detail)
		}
		b.WriteString("\n")
	}
	if len(open) > commitmentContextLimit {
		fmt.Fprintf(&b, "- …and %d more open commitments (commitment_update action=list)\n", len(open)-commitmentContextLimit)
	}
	b.WriteString("[/open commitments]")
	return b.String()
}

const commitmentToolDescription = "Keep your commitment ledger: promises and open threads that outlive this run (a check you owe later, a question waiting on the person, an install date to prepare for). action=add records one with a title, optional detail and next_followup_at (RFC 3339). action=update changes title, detail or next_followup_at of an open commitment. action=close ends one as done or dropped. action=list shows your open commitments. Open commitments return in your context each turn so you can recap them when relevant. This is not the task checklist: checklist items are steps inside one task; commitments span sessions. Record a commitment when you promise future action or an open thread would otherwise be forgotten; close it as soon as it resolves."

func (s *Server) commitmentTool(c Conversation, r Run) Tool {
	return Tool{Name: "commitment_update", Description: commitmentToolDescription, Local: true,
		Parameters: objectSchema(map[string]any{
			"action":           map[string]any{"type": "string", "enum": []string{"add", "update", "close", "list"}, "description": "What to do."},
			"id":               stringProp("Commitment id, for update and close."),
			"title":            stringProp("Short name of the promise or open thread."),
			"detail":           stringProp("What exactly is owed, and any facts needed later."),
			"next_followup_at": stringProp("When to follow up, RFC 3339; empty clears it on update."),
			"status":           map[string]any{"type": "string", "enum": []string{commitmentDone, commitmentDropped}, "description": "For close: done when fulfilled, dropped when it no longer applies."},
		}, []string{"action"}),
		Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			var in struct {
				Action         string  `json:"action"`
				ID             string  `json:"id"`
				Title          *string `json:"title"`
				Detail         *string `json:"detail"`
				NextFollowupAt *string `json:"next_followup_at"`
				Status         string  `json:"status"`
			}
			if json.Unmarshal(raw, &in) != nil {
				return "", errors.New("invalid commitment_update arguments")
			}
			switch in.Action {
			case "list":
				open, err := s.store.listCommitments(r.BotID, false, maxOpenCommitments)
				if err != nil {
					return "", err
				}
				return receiptJSON(map[string]any{"commitments": open})
			case "add":
				if in.Title == nil {
					return "", errors.New("title is required")
				}
				title, err := cleanCommitmentTitle(*in.Title)
				if err != nil {
					return "", err
				}
				detail := ""
				if in.Detail != nil {
					if detail, err = cleanCommitmentDetail(*in.Detail); err != nil {
						return "", err
					}
				}
				followup := ""
				if in.NextFollowupAt != nil {
					if followup, err = cleanFollowupAt(*in.NextFollowupAt); err != nil {
						return "", err
					}
				}
				cm, err := s.store.addCommitment(r.BotID, c.ID, title, detail, followup)
				if err != nil {
					return "", err
				}
				return receiptJSON(map[string]any{"commitment": cm})
			case "update":
				if strings.TrimSpace(in.ID) == "" {
					return "", errors.New("id is required")
				}
				var title, detail, followup *string
				if in.Title != nil {
					v, err := cleanCommitmentTitle(*in.Title)
					if err != nil {
						return "", err
					}
					title = &v
				}
				if in.Detail != nil {
					v, err := cleanCommitmentDetail(*in.Detail)
					if err != nil {
						return "", err
					}
					detail = &v
				}
				if in.NextFollowupAt != nil {
					v, err := cleanFollowupAt(*in.NextFollowupAt)
					if err != nil {
						return "", err
					}
					followup = &v
				}
				if title == nil && detail == nil && followup == nil {
					return "", errors.New("nothing to update")
				}
				cm, err := s.store.updateCommitment(r.BotID, in.ID, title, detail, followup)
				if err != nil {
					return "", err
				}
				return receiptJSON(map[string]any{"commitment": cm})
			case "close":
				if strings.TrimSpace(in.ID) == "" {
					return "", errors.New("id is required")
				}
				status := in.Status
				if status == "" {
					status = commitmentDone
				}
				cm, err := s.store.closeCommitment(r.BotID, in.ID, status)
				if err != nil {
					return "", err
				}
				return receiptJSON(map[string]any{"commitment": cm})
			default:
				return "", errors.New("action must be add, update, close or list")
			}
		}}
}

// routeCommitments serves the read-only ledger list. ?bot_id= narrows to one
// Bot; without it every Bot's open commitments come back, grouped by Bot.
func (s *Server) routeCommitments(w http.ResponseWriter, r *http.Request, path string) bool {
	if path != "commitments" {
		return false
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
		return true
	}
	includeClosed := r.URL.Query().Get("closed") == "1"
	botID := strings.TrimSpace(r.URL.Query().Get("bot_id"))
	var botIDs []string
	if botID != "" {
		botIDs = []string{botID}
	} else {
		rows, err := s.store.db.Query(`SELECT DISTINCT bot_id FROM commitments ORDER BY bot_id`)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "storage", "commitments unavailable")
			return true
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				botIDs = append(botIDs, id)
			}
		}
	}
	out := []Commitment{}
	for _, id := range botIDs {
		list, err := s.store.listCommitments(id, includeClosed, 200)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "storage", "commitments unavailable")
			return true
		}
		out = append(out, list...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"commitments": out})
	return true
}
