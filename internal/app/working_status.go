package app

import "database/sql"

// WorkingRunStatus is the one-line status of a background run, shown on the
// sidebar row while the Bot works outside the open conversation. It reports
// only observed state, never an inferred task: the run's latest progress
// note when it wrote one, else the tool it is running now, else a plain
// queued/thinking marker the client words in the person's language.
type WorkingRunStatus struct {
	BotID string `json:"bot_id"`
	RunID string `json:"run_id"`
	// Kind is "progress" (Text is the note), "tool" (Tool is the tool name),
	// "queued" or "thinking".
	Kind string `json:"kind"`
	Text string `json:"text,omitempty"`
	Tool string `json:"tool,omitempty"`
}

// workingStatusRunes caps the progress note carried to the sidebar; the row
// shows one line and clips further.
const workingStatusRunes = 80

type activeRunRef struct {
	conversationID string
	botID          string
	runID          string
	status         string
}

// fillWorkingStatuses attaches each active run's one-line status to its
// conversation and, like WorkingBotIDs, to the Bot's canonical DM when the
// run lives in a hidden trace (a delegated or subagent run). One status per
// Bot per conversation: runs arrive newest first, so the first wins.
func (s *Store) fillWorkingStatuses(out []Conversation, byID map[string]*Conversation, runs []activeRunRef) error {
	for _, run := range runs {
		status, err := s.workingRunStatus(run)
		if err != nil {
			return err
		}
		attach := func(c *Conversation) {
			for _, existing := range c.WorkingStatus {
				if existing.BotID == run.botID {
					return
				}
			}
			c.WorkingStatus = append(c.WorkingStatus, status)
		}
		if c := byID[run.conversationID]; c != nil {
			attach(c)
		}
		for i := range out {
			if out[i].Kind == "dm" && out[i].BotID == run.botID {
				attach(&out[i])
			}
		}
	}
	return nil
}

func (s *Store) workingRunStatus(run activeRunRef) (WorkingRunStatus, error) {
	status := WorkingRunStatus{BotID: run.botID, RunID: run.runID, Kind: "thinking"}
	if run.status == "queued" {
		status.Kind = "queued"
		return status, nil
	}
	var note sql.NullString
	err := s.db.QueryRow(`SELECT content FROM messages WHERE run_id=? AND role='assistant' AND kind='progress' AND TRIM(content)<>'' ORDER BY seq DESC LIMIT 1`, run.runID).Scan(&note)
	if err != nil && err != sql.ErrNoRows {
		return status, err
	}
	if note.Valid {
		if text := plainPreview(note.String, workingStatusRunes); text != "" {
			status.Kind = "progress"
			status.Text = text
			return status, nil
		}
	}
	var tool sql.NullString
	err = s.db.QueryRow(`SELECT name FROM tool_activities WHERE run_id=? AND status IN ('running','queued') ORDER BY updated_at DESC LIMIT 1`, run.runID).Scan(&tool)
	if err != nil && err != sql.ErrNoRows {
		return status, err
	}
	if tool.Valid && tool.String != "" {
		status.Kind = "tool"
		status.Tool = tool.String
	}
	return status, nil
}
