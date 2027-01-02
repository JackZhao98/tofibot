package app

import (
	"path/filepath"
	"testing"
)

func TestBackgroundRunsListsSpawnedActiveRuns(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	must := func(query string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	must(`INSERT INTO conversations(id,kind,name,updated_at) VALUES('origin','dm','',?)`, now())
	must(`INSERT INTO conversations(id,kind,name,updated_at,user_visible) VALUES('hidden','group','',?,0)`, now())
	must(`INSERT INTO bots(id,name,instructions,model,dm_conversation_id,created_at) VALUES('bot1','Tofi','','m','origin',?)`, now())
	origin := Conversation{ID: "origin"}
	hidden := Conversation{ID: "hidden"}
	bot := Bot{ID: "bot1"}
	insert := func(id, conv, originID, kind, status string) {
		t.Helper()
		if _, err := s.db.Exec(`INSERT INTO runs(id,conversation_id,bot_id,status,kind,origin_conversation_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			id, conv, bot.ID, status, kind, originID, now(), now()); err != nil {
			t.Fatal(err)
		}
	}
	insert("sub1", hidden.ID, origin.ID, "subagent", "running")
	insert("done1", hidden.ID, origin.ID, "subagent", "succeeded")
	insert("local1", origin.ID, origin.ID, "", "running")
	insert("other1", hidden.ID, "elsewhere", "subagent", "running")

	runs, err := s.BackgroundRuns(origin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].ID != "sub1" || runs[0].Kind != "subagent" || runs[0].BotName != "Tofi" {
		t.Fatalf("runs = %+v", runs)
	}
	// Cancellation reuses the generic run cancel path.
	if err := s.cancelRunTree("sub1", make(stopBatch)); err != nil {
		t.Fatal(err)
	}
	runs, err = s.BackgroundRuns(origin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 0 {
		t.Fatalf("after cancel runs = %+v", runs)
	}
}
