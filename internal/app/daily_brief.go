package app

// Daily brief: an opt-in morning summary from the Primary Assistant in its direct chat. It is an ordinary daily
// schedule (so it shows in Tasks, can be paused or edited there, and its result notifies like any task result); this
// file only remembers which schedule is the brief and keeps one at most.
//
//	GET /api/daily-brief  {"enabled":bool,"time":"HH:MM","schedule_id":"","bot_id":""}
//	PUT /api/daily-brief  {"enabled":bool,"time":"HH:MM"}

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
)

const dailyBriefDefaultTime = "08:00"

// dailyBriefInstructions are model-facing, so English whatever the page language.
const dailyBriefInstructions = `Prepare the person's daily brief. Use only what you can check now; leave out a section that has nothing, and do not guess.
1. Today's calendar: list today's events in time order with start time and title, if a calendar tool is available.
2. Mail: read the mail that arrived in the last 24 hours, if a Gmail tool is available. List only what needs a reply or matters today, each with the sender, the subject and one sentence on why.
3. Work in this workspace: call read_workspace_activity once. Report the tasks that finished, failed or stopped and the questions and approvals waiting for the person, one line each with the chat's name; group repeats of one scheduled task into one line.
4. Open items: anything the person asked you to follow up on that is still open.
Keep it short enough to read in one minute. Do not send, delete, archive or label any mail, and do not change anything; this is a read-only summary. Post the brief in this chat, in the language the person writes to you in.`

// dailyBriefInstructionsV1 is the text briefs were created with before read_workspace_activity (v0.6.4 to rc.22):
// its work section read only the brief's own chat. migrateDailyBrief moves a brief that still has it to the current text.
var dailyBriefInstructionsV1 = strings.Replace(dailyBriefInstructions, dailyBriefWorkLine, dailyBriefWorkLineV1, 1)

const (
	dailyBriefWorkLine   = "3. Work in this workspace: call read_workspace_activity once. Report the tasks that finished, failed or stopped and the questions and approvals waiting for the person, one line each with the chat's name; group repeats of one scheduled task into one line."
	dailyBriefWorkLineV1 = "3. Work in this workspace: with inspect_recent_runs, report tasks that finished, failed or are waiting for the person since the previous brief, one line each."
)

var dailyBriefTimePattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

type dailyBriefState struct {
	Enabled    bool   `json:"enabled"`
	Time       string `json:"time"`
	ScheduleID string `json:"schedule_id,omitempty"`
	BotID      string `json:"bot_id,omitempty"`
}

func migrateDailyBrief(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS daily_brief(id INTEGER PRIMARY KEY CHECK(id=1),schedule_id TEXT NOT NULL,updated_at TEXT NOT NULL)`); err != nil {
		return err
	}
	// A brief made before read_workspace_activity: give it the current instructions unless the person edited them.
	_, err := db.Exec(`UPDATE schedules SET content=? WHERE id=(SELECT schedule_id FROM daily_brief WHERE id=1) AND content=?`, dailyBriefInstructions, dailyBriefInstructionsV1)
	return err
}

func (s *Store) dailyBrief() (dailyBriefState, error) {
	out := dailyBriefState{Time: dailyBriefDefaultTime}
	var id string
	err := s.db.QueryRow(`SELECT schedule_id FROM daily_brief WHERE id=1`).Scan(&id)
	if err == sql.ErrNoRows || id == "" {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	sch, err := s.GetSchedule(id)
	if err != nil || sch.Status == "deleted" {
		return out, nil // removed in Tasks: the brief is off
	}
	out.ScheduleID, out.BotID = sch.ID, sch.BotID
	out.Enabled = sch.Status == "active"
	if sch.DailyTime != "" {
		out.Time = sch.DailyTime
	}
	return out, nil
}

var errNoPrimaryAssistant = errors.New("no_primary_assistant")

func (s *Store) setDailyBrief(enabled bool, clock, title string) (dailyBriefState, error) {
	current, err := s.dailyBrief()
	if err != nil {
		return current, err
	}
	if current.ScheduleID != "" && (!enabled || clock != current.Time) {
		if err = s.DeleteSchedule(current.ScheduleID); err != nil {
			return current, err
		}
		_, _ = s.db.Exec(`DELETE FROM daily_brief WHERE id=1`)
		current = dailyBriefState{Time: clock}
	}
	if !enabled || current.Enabled {
		current.Time = clock
		return current, nil
	}
	botID, err := s.PrimaryBotID()
	if err != nil || botID == "" {
		return current, errNoPrimaryAssistant
	}
	var conv string
	if err = s.db.QueryRow(`SELECT c.id FROM bots b JOIN conversations c ON c.id=b.dm_conversation_id WHERE b.id=? AND c.kind='dm' AND c.user_visible=1`, botID).Scan(&conv); err != nil {
		return current, errNoPrimaryAssistant
	}
	sch, err := s.CreateSchedule(conv, botID, ScheduleSpec{Title: title, CreatedBy: "user", Content: dailyBriefInstructions, Kind: "daily", DailyTime: clock})
	if err != nil {
		return current, err
	}
	if _, err = s.db.Exec(`INSERT INTO daily_brief(id,schedule_id,updated_at) VALUES(1,?,?) ON CONFLICT(id) DO UPDATE SET schedule_id=excluded.schedule_id,updated_at=excluded.updated_at`, sch.ID, now()); err != nil {
		return current, err
	}
	return dailyBriefState{Enabled: true, Time: clock, ScheduleID: sch.ID, BotID: botID}, nil
}

func (s *Server) routeDailyBrief(w http.ResponseWriter, r *http.Request, path string) bool {
	if path != "daily-brief" {
		return false
	}
	switch r.Method {
	case http.MethodGet:
		state, err := s.store.dailyBrief()
		if err != nil {
			writeErr(w, 500, "storage", err.Error())
			return true
		}
		writeJSON(w, 200, state)
	case http.MethodPut:
		var in struct {
			Enabled bool   `json:"enabled"`
			Time    string `json:"time"`
			Title   string `json:"title"` // the schedule's name in the person's language
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&in); err != nil {
			writeErr(w, 400, "bad_json", "invalid body")
			return true
		}
		if in.Time == "" {
			in.Time = dailyBriefDefaultTime
		}
		if !dailyBriefTimePattern.MatchString(in.Time) {
			writeErr(w, 400, "invalid_time", "time must be HH:MM")
			return true
		}
		title := strings.TrimSpace(in.Title)
		if title == "" || len([]rune(title)) > 80 {
			title = "Daily brief"
		}
		state, err := s.store.setDailyBrief(in.Enabled, in.Time, title)
		switch {
		case errors.Is(err, errNoPrimaryAssistant):
			writeErr(w, http.StatusConflict, "no_primary_assistant", "no Primary Assistant with a direct chat")
		case err != nil:
			writeErr(w, 400, "schedule_rejected", err.Error())
		default:
			writeJSON(w, 200, state)
		}
	default:
		writeErr(w, 405, "method_not_allowed", "use GET or PUT")
	}
	return true
}
