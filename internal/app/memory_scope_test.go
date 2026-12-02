package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// A memory a Bot saved carries the turn that caused it, and the scope follows the conversation kind.
func TestMemoryScopeAndSourceOnSave(t *testing.T) {
	s, err := NewServer(Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	b, _ := s.store.CreateBot("bot", "instructions", "model")
	c, _ := s.store.GetConversation(b.DMConversationID)
	m, err := s.store.addMemoryScoped(c.ID, b.ID, memoryScopeBot, "msg-1", "run-1", MemoryInput{Content: "likes tea"}, memoryOriginUserTurn)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.store.GetMemory(m.ID)
	if got.Scope != "bot" || got.SourceMessageID != "msg-1" || got.SourceRunID != "run-1" {
		t.Fatalf("memory=%+v", got)
	}
	plain, _ := s.store.AddMemory(c.ID, b.ID, "typed by hand")
	if got, _ = s.store.GetMemory(plain.ID); got.Scope != "bot" || got.SourceMessageID != "" {
		t.Fatalf("typed memory=%+v", got)
	}
}

// Sharing a memory moves it into every Bot's context; taking it back returns it to its Bot.
func TestSharedMemoryReachesOtherBotsAndCanBeTakenBack(t *testing.T) {
	s, err := NewServer(Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, _ := s.store.CreateBot("a", "instructions", "model")
	b, _ := s.store.CreateBot("b", "instructions", "model")
	ca, _ := s.store.GetConversation(a.DMConversationID)
	cb, _ := s.store.GetConversation(b.DMConversationID)
	m, _ := s.store.AddMemory(ca.ID, a.ID, "shared fact")
	if ms, _ := s.scopedMemories(cb, b.ID); len(ms) != 0 {
		t.Fatalf("private memory leaked: %+v", ms)
	}
	shared := memoryScopeShared
	if _, err := s.store.PatchMemory(m.ID, MemoryPatch{Scope: &shared}); err != nil {
		t.Fatal(err)
	}
	if ms, _ := s.scopedMemories(cb, b.ID); len(ms) != 1 || ms[0].Content != "shared fact" {
		t.Fatalf("shared memory missing: %+v", ms)
	}
	if ms, _ := s.scopedMemories(ca, a.ID); len(ms) != 1 {
		t.Fatalf("owner sees it %d times", len(ms))
	}
	if ms, _ := s.store.MemoriesForConversation(cb.ID, cb); len(ms) != 1 {
		t.Fatalf("panel list: %+v", ms)
	}
	if _, _, err := (&Server{store: s.store}).sharedToolDelete(cb, b, m.ID); err == nil {
		t.Fatal("a Bot deleted a shared memory")
	}
	bot := memoryScopeBot
	back, err := s.store.PatchMemory(m.ID, MemoryPatch{Scope: &bot})
	if err != nil || back.Scope != "bot" || back.BotID != a.ID {
		t.Fatalf("back=%+v err=%v", back, err)
	}
	if ms, _ := s.scopedMemories(cb, b.ID); len(ms) != 0 {
		t.Fatalf("still shared: %+v", ms)
	}
	group := "group"
	if _, err := s.store.PatchMemory(m.ID, MemoryPatch{Scope: &group}); err == nil || !strings.Contains(err.Error(), "scope") {
		t.Fatalf("group scope accepted: %v", err)
	}
}

// Rows written before scopes existed are backfilled, and running the backfill again changes nothing.
func TestLegacyMemoryScopeBackfillIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	s, err := NewServer(Config{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.store.CreateBot("bot", "instructions", "model")
	b2, _ := s.store.CreateBot("bot2", "instructions", "model")
	g, err := s.store.CreateGroup("team", []string{b.ID, b2.ID})
	if err != nil {
		t.Fatal(err)
	}
	m1, _ := s.store.AddMemory(b.DMConversationID, b.ID, "dm fact")
	m2, err := s.store.AddMemory(g.ID, "", "group fact")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.db.Exec(`UPDATE memories SET scope=''`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	for i := 0; i < 2; i++ {
		s, err = NewServer(Config{DataDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		g1, _ := s.store.GetMemory(m1.ID)
		g2, err := s.store.GetMemory(m2.ID)
		if err != nil {
			t.Fatal(err)
		}
		if g1.Scope != "bot" || g2.Scope != "group" {
			t.Fatalf("pass %d: dm=%q group=%q", i, g1.Scope, g2.Scope)
		}
		s.Close()
	}
}

func (s *Server) sharedToolDelete(c Conversation, b Bot, id string) (string, Run, error) {
	_, r, _, _ := s.store.AddUserRun(c.ID, b.ID, "hello", "tool")
	for _, tool := range s.longTermMemoryTools(c, r) {
		if tool.Name == "delete_memory" {
			out, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"`+id+`"}`))
			return out, r, err
		}
	}
	return "", r, errors.New("no delete tool")
}

// Deleting the Bot or group that wrote a shared memory keeps it for the remaining Bots.
func TestSharedMemorySurvivesDeletingItsOrigin(t *testing.T) {
	s, err := NewServer(Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, _ := s.store.CreateBot("a", "instructions", "model")
	b, _ := s.store.CreateBot("b", "instructions", "model")
	g, err := s.store.CreateGroup("team", []string{a.ID, b.ID})
	if err != nil {
		t.Fatal(err)
	}
	shared := memoryScopeShared
	fromBot, _ := s.store.AddMemory(a.DMConversationID, a.ID, "from bot a")
	fromGroup, _ := s.store.AddMemory(g.ID, "", "from the group")
	for _, m := range []Memory{fromBot, fromGroup} {
		if _, err := s.store.PatchMemory(m.ID, MemoryPatch{Scope: &shared}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.store.DeleteGroup(g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.DeleteBotReassigning(a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	cb, _ := s.store.GetConversation(b.DMConversationID)
	ms, _ := s.scopedMemories(cb, b.ID)
	if len(ms) != 2 {
		t.Fatalf("shared memories after deleting origins: %+v", ms)
	}
}
