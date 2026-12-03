package app

import (
	"errors"
	"fmt"
	"testing"
)

func TestDefaultGroupAssignmentIsDeterministicAndIdempotent(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// The Primary Assistant (first Bot) is not a member here; with it as a
	// member it always starts (group_small_talk_test.go).
	s.CreateBot("host", "", "host-model")
	a, _ := s.CreateBot("alpha", "", "alpha-model")
	b, _ := s.CreateBot("bravo", "", "bravo-model")
	c, _ := s.CreateBot("charlie", "", "charlie-model")
	group, _ := s.CreateGroup("routing", []string{a.ID, b.ID, c.ID})
	if _, err = s.SetBotArchived(c.ID, true); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		client := fmt.Sprintf("input-%d", i)
		_, runs, duplicate, err := s.AddUserRuns(group.ID, "unaddressed message", client, nil)
		if err != nil || duplicate || len(runs) != 1 {
			t.Fatalf("starter=%+v duplicate=%v err=%v", runs, duplicate, err)
		}
		r := runs[0]
		if r.Kind != runKindGroupChat || r.BotID != a.ID || r.Model == "" {
			t.Fatalf("want earliest member alpha, got %+v", r)
		}
		_, again, duplicate, err := s.AddUserRuns(group.ID, "ignored retry", client, nil)
		if err != nil || !duplicate || len(again) != 1 || again[0].ID != r.ID {
			t.Fatalf("retry=%+v %v", again, err)
		}
		if err = s.CancelRunTree(r.ID); err != nil {
			t.Fatal(err)
		}
	}
	// Once bravo has spoken in the group, it takes unrouted messages.
	if _, err = s.db.Exec(`INSERT INTO messages(id,conversation_id,seq,role,kind,sender_bot_id,content,created_at)
		VALUES('m-bravo',?,(SELECT COALESCE(MAX(seq),0)+1 FROM messages WHERE conversation_id=?),'assistant','',?,'hi','2026-12-02T00:00:00Z')`, group.ID, group.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	_, runs, _, err := s.AddUserRuns(group.ID, "after bravo spoke", "input-last", nil)
	if err != nil || len(runs) != 1 || runs[0].BotID != b.ID {
		t.Fatalf("want last speaker bravo, got %+v %v", runs, err)
	}
}

func TestDefaultGroupAssignmentRejectsWhenAllMembersArchived(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, _ := s.CreateBot("alpha", "", "model")
	b, _ := s.CreateBot("bravo", "", "model")
	group, _ := s.CreateGroup("routing", []string{a.ID, b.ID})
	if _, err = s.SetBotArchived(a.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetBotArchived(b.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = s.AddUserRuns(group.ID, "no one", "empty", nil); !errors.Is(err, ErrNoActiveMembers) {
		t.Fatalf("err=%v", err)
	}
}
