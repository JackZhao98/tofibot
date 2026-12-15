package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDailyBriefReadsTheWholeWorkspaceSinceThePreviousBrief(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.db.Exec(`INSERT INTO user_preferences(id,timezone,updated_at) VALUES(1,'UTC',?) ON CONFLICT(id) DO UPDATE SET timezone='UTC'`, now()); err != nil {
		t.Fatal(err)
	}
	ada, _ := s.CreateBot("Ada", "", "model")
	bob, _ := s.CreateBot("Bob", "", "model")
	brief, err := s.setDailyBrief(true, "08:00", "Daily brief")
	if err != nil || brief.BotID != ada.ID {
		t.Fatalf("brief: %+v %v", brief, err)
	}
	other, err := s.CreateSchedule(bob.DMConversationID, bob.ID, ScheduleSpec{Title: "Nightly digest", CreatedBy: "user", Content: "digest", Kind: "daily", DailyTime: "21:00"})
	if err != nil {
		t.Fatal(err)
	}
	at := func(h int) string {
		return time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC).Add(time.Duration(h) * time.Hour).Format(time.RFC3339Nano)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, e := s.db.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	run := func(id, conv, bot, status, errText, parent, trigger string, h int) {
		exec(`INSERT INTO runs(id,conversation_id,bot_id,status,error,parent_run_id,trigger_message_id,created_at,updated_at) VALUES(?,?,?,?,?,NULLIF(?,''),?,?,?)`, id, conv, bot, status, errText, parent, trigger, at(h), at(h))
	}
	seq := 0
	msg := func(id, conv, role, bot, runID, kind, content string, h int) {
		seq++
		exec(`INSERT INTO messages(id,conversation_id,seq,role,sender_bot_id,run_id,kind,content,created_at) VALUES(?,?,?,?,NULLIF(?,''),?,?,?,?)`, id, conv, seq, role, bot, runID, kind, content, at(h))
	}
	occ := func(schedule, runID string, h int, title string) {
		exec(`INSERT INTO schedule_occurrences(schedule_id,scheduled_for_utc,run_id,title,created_at) VALUES(?,?,?,?,?)`, schedule, at(h), runID, title, at(h))
	}
	// The previous brief ran at 08:00; this one at 32:00 (the next morning).
	// The previous brief came from an earlier brief schedule (the person turned it off and on): it still counts as
	// the previous brief, by its text, and is never listed as a task.
	msg("brief-1-ask", ada.DMConversationID, "user", "", "brief-1", "scheduled_task", dailyBriefInstructionsV1, 8)
	// Its run ended at the window's start (updated_at = since), so only the brief filter keeps it out of the tasks.
	run("brief-1", ada.DMConversationID, ada.ID, "done", "", "", "brief-1-ask", 8)
	msg("brief-2-ask", ada.DMConversationID, "user", "", "brief-2", "scheduled_task", dailyBriefInstructions, 32)
	run("brief-2", ada.DMConversationID, ada.ID, "running", "", "", "brief-2-ask", 32)
	occ(brief.ScheduleID, "brief-2", 32, "Daily brief")
	// Before the previous brief: left out.
	msg("old-ask", bob.DMConversationID, "user", "", "old", "", "OLD_REQUEST", 5)
	run("old", bob.DMConversationID, bob.ID, "done", "", "", "old-ask", 5)
	// In Bob's chat since then: a finished request (its answer came from a handoff child) and a failure.
	msg("ask", bob.DMConversationID, "user", "", "done-1", "", "Book a table for Friday", 10)
	run("done-1", bob.DMConversationID, bob.ID, "done", "", "", "ask", 10)
	run("child", bob.DMConversationID, bob.ID, "done", "", "done-1", "", 11)
	msg("progress", bob.DMConversationID, "assistant", bob.ID, "child", "progress", "PROGRESS_NOTE", 11)
	msg("answer", bob.DMConversationID, "assistant", bob.ID, "child", "", "Booked for 19:00 at Nori.", 11)
	msg("ask-2", bob.DMConversationID, "user", "", "fail-1", "", "Upload the report", 12)
	run("fail-1", bob.DMConversationID, bob.ID, "failed", "Notion refused the write", "", "ask-2", 12)
	run("digest", bob.DMConversationID, bob.ID, "interrupted", "stopped by the person", "", "", 21)
	occ(other.ID, "digest", 21, "Nightly digest")
	// A hidden conversation is never read.
	exec(`INSERT INTO conversations(id,kind,name,bot_id,updated_at,user_visible) VALUES('internal','dm','HIDDEN_CHAT',?,?,0)`, ada.ID, now())
	run("hidden", "internal", ada.ID, "done", "", "", "", 13)
	// An approval still waiting for the person.
	exec(`INSERT INTO questions(id,run_id,conversation_id,bot_id,type,prompt,status,created_at,updated_at) VALUES('q1','fail-1',?,?,'approval','Send the invoice to Lin?','pending',?,?)`, bob.DMConversationID, bob.ID, at(12), at(12))

	activity, err := s.workspaceActivity(context.Background(), Run{ID: "brief-2"}, time.Date(2026, 12, 15, 8, 1, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if activity.Since != at(8) || activity.FirstBrief {
		t.Fatalf("window: %+v", activity)
	}
	data, _ := json.Marshal(activity)
	text := string(data)
	for _, leak := range []string{"OLD_REQUEST", "PROGRESS_NOTE", "HIDDEN_CHAT", "Daily brief", "daily brief"} {
		if strings.Contains(text, leak) {
			t.Fatalf("%s should not be read: %s", leak, text)
		}
	}
	if len(activity.Tasks) != 3 {
		t.Fatalf("tasks: %s", text)
	}
	byStatus := map[string]briefTask{}
	for _, task := range activity.Tasks {
		byStatus[task.Status] = task
	}
	if got := byStatus["finished"]; got.Request != "Book a table for Friday" || got.Result != "Booked for 19:00 at Nori." || got.Bot != "Bob" {
		t.Fatalf("finished: %+v", got)
	}
	if got := byStatus["failed"]; got.Error != "Notion refused the write" || got.Request != "Upload the report" {
		t.Fatalf("failed: %+v", got)
	}
	if got := byStatus["stopped"]; got.Schedule != "Nightly digest" || got.Request != "Nightly digest" {
		t.Fatalf("stopped: %+v", got)
	}
	if len(activity.Waiting) != 1 || activity.Waiting[0].Kind != "approval" || activity.Waiting[0].Prompt != "Send the invoice to Lin?" {
		t.Fatalf("waiting: %+v", activity.Waiting)
	}

	// Only the brief run gets the tool.
	srv := &Server{store: s}
	c, _ := s.GetConversation(ada.DMConversationID)
	if len(srv.briefActivityTools(c, Run{ID: "brief-2"})) != 1 || len(srv.briefActivityTools(c, Run{ID: "done-1"})) != 0 {
		t.Fatal("read_workspace_activity must be offered to the brief run only")
	}
	if _, err = s.workspaceActivity(context.Background(), Run{ID: "done-1"}, time.Now()); err == nil {
		t.Fatal("a run that is not the brief must be refused")
	}
}

func TestFirstBriefLooksBackOneDayAndOldBriefsMoveToTheNewText(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.db.Exec(`INSERT INTO user_preferences(id,timezone,updated_at) VALUES(1,'UTC',?) ON CONFLICT(id) DO UPDATE SET timezone='UTC'`, now()); err != nil {
		t.Fatal(err)
	}
	ada, _ := s.CreateBot("Ada", "", "model")
	brief, _ := s.setDailyBrief(true, "08:00", "Daily brief")
	when := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	if _, err = s.db.Exec(`INSERT INTO runs(id,conversation_id,bot_id,status,created_at,updated_at) VALUES('b1',?,?,'running',?,?)`, ada.DMConversationID, ada.ID, when.Format(time.RFC3339Nano), when.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO schedule_occurrences(schedule_id,scheduled_for_utc,run_id,created_at) VALUES(?,?,'b1',?)`, brief.ScheduleID, when.Format(time.RFC3339Nano), now()); err != nil {
		t.Fatal(err)
	}
	activity, err := s.workspaceActivity(context.Background(), Run{ID: "b1"}, when)
	if err != nil || !activity.FirstBrief || activity.Since != when.Add(-24*time.Hour).Format(time.RFC3339Nano) {
		t.Fatalf("first brief: %+v %v", activity, err)
	}

	if !strings.Contains(dailyBriefInstructionsV1, "inspect_recent_runs") || strings.Contains(dailyBriefInstructions, "inspect_recent_runs") {
		t.Fatal("the V1 text must be the old work section and the current text the new one")
	}
	if _, err = s.db.Exec(`UPDATE schedules SET content=? WHERE id=?`, dailyBriefInstructionsV1, brief.ScheduleID); err != nil {
		t.Fatal(err)
	}
	if err = migrateDailyBrief(s.db); err != nil {
		t.Fatal(err)
	}
	if sch, _ := s.GetSchedule(brief.ScheduleID); sch.Content != dailyBriefInstructions {
		t.Fatalf("old brief text kept: %q", sch.Content)
	}
	edited := dailyBriefInstructionsV1 + " Also list the weather."
	_, _ = s.db.Exec(`UPDATE schedules SET content=? WHERE id=?`, edited, brief.ScheduleID)
	_ = migrateDailyBrief(s.db)
	if sch, _ := s.GetSchedule(brief.ScheduleID); sch.Content != edited {
		t.Fatal("a brief the person edited must keep their text")
	}
}
