package app

import "testing"

// The sidebar row of a Bot working in the background carries a one-line
// status: its latest progress note wins, a running tool is the fallback,
// and a run in a hidden trace surfaces on the Bot's canonical DM.
func TestConversationListWorkingStatus(t *testing.T) {
	s := seedLargeAccount(t, 1)
	if err := migrateToolActivity(s.db); err != nil {
		t.Fatal(err)
	}
	// conv_001/bot_001: running with a progress note and a running tool;
	// the note is the status.
	// conv_002/bot_002: running with only a tool.
	// conv_003/bot_003: queued.
	// A hidden-trace run for bot_004 lives in conv_100 (a group row here);
	// its status must also land on bot_004's DM, conv_004.
	stmts := []string{
		`INSERT INTO runs(id,conversation_id,bot_id,status,created_at,updated_at) VALUES
			('run_note','conv_001','bot_001','running','2026-02-01T00:00:00Z','2026-02-01T00:04:00Z'),
			('run_tool','conv_002','bot_002','running','2026-02-01T00:00:00Z','2026-02-01T00:03:00Z'),
			('run_queue','conv_003','bot_003','queued','2026-02-01T00:00:00Z','2026-02-01T00:02:00Z'),
			('run_hidden','conv_100','bot_004','running','2026-02-01T00:00:00Z','2026-02-01T00:01:00Z')`,
		`INSERT INTO messages(id,conversation_id,seq,role,kind,sender_bot_id,run_id,content,created_at) VALUES
			('msg_note_old','conv_001',900,'assistant','progress','bot_001','run_note','checking the sidebar rows','2026-02-01T00:01:00Z'),
			('msg_note','conv_001',901,'assistant','progress','bot_001','run_note','**finishing** the computer audit','2026-02-01T00:02:00Z'),
			('msg_hidden','conv_100',900,'assistant','progress','bot_004','run_hidden','auditing the status line','2026-02-01T00:01:00Z')`,
		`INSERT INTO tool_activities(conversation_id,bot_id,run_id,call_id,name,status,started_at,updated_at) VALUES
			('conv_001','bot_001','run_note','call_1','read_file','running','2026-02-01T00:03:00Z','2026-02-01T00:03:00Z'),
			('conv_002','bot_002','run_tool','call_2','web_search','running','2026-02-01T00:03:00Z','2026-02-01T00:03:00Z')`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.ListConversations(true)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Conversation{}
	for _, c := range list {
		byID[c.ID] = c
	}
	want := map[string]WorkingRunStatus{
		"conv_001": {BotID: "bot_001", RunID: "run_note", Kind: "progress", Text: "finishing the computer audit"},
		"conv_002": {BotID: "bot_002", RunID: "run_tool", Kind: "tool", Tool: "web_search"},
		"conv_003": {BotID: "bot_003", RunID: "run_queue", Kind: "queued"},
		"conv_004": {BotID: "bot_004", RunID: "run_hidden", Kind: "progress", Text: "auditing the status line"},
	}
	for convID, expected := range want {
		got := byID[convID].WorkingStatus
		if len(got) != 1 || got[0] != expected {
			t.Fatalf("%s working status %+v, want [%+v]", convID, got, expected)
		}
	}
	if got := byID["conv_005"].WorkingStatus; len(got) != 0 {
		t.Fatalf("idle conversation carries status %+v", got)
	}
}
