package app

// Background runs: work a Bot dispatched out of this conversation —
// delegated member runs today, volatile subagents (kind "subagent") once
// they land. They run in hidden conversations, so the spawning
// conversation needs its own list to see and cancel them. Cancellation
// reuses POST /api/runs/{id}/cancel, which already works for any run.

import (
	"net/http"
	"strings"
)

type BackgroundRun struct {
	ID        string `json:"id"`
	BotID     string `json:"bot_id"`
	BotName   string `json:"bot_name"`
	Kind      string `json:"kind,omitempty"`
	Status    string `json:"status"`
	Title     string `json:"title,omitempty"`
	CreatedAt string `json:"created_at"`
}

// BackgroundRuns lists active runs spawned from this conversation that
// live elsewhere (origin_conversation_id points here, the run itself is
// in a hidden trace conversation).
func (s *Store) BackgroundRuns(conversationID string) ([]BackgroundRun, error) {
	rows, err := s.db.Query(`
		SELECT r.id, r.bot_id, COALESCE(b.name,''), r.kind, r.status,
		       COALESCE((SELECT m.content FROM messages m WHERE m.id = r.trigger_message_id), ''),
		       r.created_at
		FROM runs r LEFT JOIN bots b ON b.id = r.bot_id
		WHERE r.origin_conversation_id = ? AND r.conversation_id <> ?
		  AND r.status IN ('queued','running','waiting')
		ORDER BY r.created_at, r.id`, conversationID, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BackgroundRun{}
	for rows.Next() {
		var run BackgroundRun
		var trigger string
		if err := rows.Scan(&run.ID, &run.BotID, &run.BotName, &run.Kind, &run.Status, &trigger, &run.CreatedAt); err != nil {
			return nil, err
		}
		run.Title = backgroundRunTitle(trigger)
		out = append(out, run)
	}
	return out, rows.Err()
}

// backgroundRunTitle takes the first non-empty line of the trigger
// message, trimmed to a chip-sized label.
func backgroundRunTitle(content string) string {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if r := []rune(line); len(r) > 80 {
			return string(r[:80]) + "…"
		}
		return line
	}
	return ""
}

func (s *Server) backgroundRuns(w http.ResponseWriter, r *http.Request, conversationID string) {
	runs, err := s.store.BackgroundRuns(conversationID)
	if err != nil {
		writeErr(w, 500, "storage", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"runs": runs})
}
