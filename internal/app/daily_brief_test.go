package app

import "testing"

func TestDailyBriefIsOneScheduleOnThePrimaryAssistant(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.db.Exec(`INSERT INTO user_preferences(id,timezone,updated_at) VALUES(1,'UTC',?) ON CONFLICT(id) DO UPDATE SET timezone='UTC'`, now()); err != nil {
		t.Fatal(err)
	}
	bot, _ := s.CreateBot("Ada", "", "model")
	on, err := s.setDailyBrief(true, "07:30", "每日简报")
	if err != nil || !on.Enabled || on.BotID != bot.ID || on.Time != "07:30" {
		t.Fatalf("on: %+v %v", on, err)
	}
	again, _ := s.setDailyBrief(true, "07:30", "每日简报")
	if again.ScheduleID != on.ScheduleID {
		t.Fatalf("made a second schedule: %+v", again)
	}
	moved, _ := s.setDailyBrief(true, "09:00", "每日简报")
	if moved.ScheduleID == on.ScheduleID || moved.Time != "09:00" {
		t.Fatalf("time change: %+v", moved)
	}
	if old, _ := s.GetSchedule(on.ScheduleID); old.Status != "deleted" {
		t.Fatalf("old schedule kept: %+v", old)
	}
	off, _ := s.setDailyBrief(false, "09:00", "每日简报")
	if off.Enabled {
		t.Fatalf("off: %+v", off)
	}
	if sch, _ := s.GetSchedule(moved.ScheduleID); sch.Status != "deleted" {
		t.Fatalf("schedule kept after off: %+v", sch)
	}
	state, _ := s.dailyBrief()
	if state.Enabled || state.ScheduleID != "" {
		t.Fatalf("state: %+v", state)
	}
}
