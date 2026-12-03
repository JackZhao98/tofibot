package app

import (
	"errors"
	"strings"
	"testing"
)

// reviseFixture: a direct chat with one finished exchange (question, answer).
func reviseFixture(t *testing.T, question, answer string) (*Store, Bot, Message, Run) {
	t.Helper()
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	bot, err := s.CreateBot("Ada", "", "model")
	if err != nil {
		t.Fatal(err)
	}
	m, runs, _, err := s.AddUserRuns(bot.DMConversationID, question, "c-"+question, []runSpec{{BotID: bot.ID, Model: "model"}})
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%v err=%v", runs, err)
	}
	finishWithAnswer(t, s, bot, runs[0], answer)
	return s, bot, m, runs[0]
}

func finishWithAnswer(t *testing.T, s *Store, bot Bot, run Run, answer string) {
	t.Helper()
	var seq int64
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq),0)+1 FROM messages WHERE conversation_id=?`, bot.DMConversationID).Scan(&seq)
	postStoredMessage(t, s, Message{ID: "a-" + run.ID, ConversationID: bot.DMConversationID, Seq: seq, Role: "assistant", SenderBotID: bot.ID, RunID: run.ID, Content: answer})
	if _, err := s.db.Exec(`UPDATE runs SET status='completed' WHERE id=?`, run.ID); err != nil {
		t.Fatal(err)
	}
}

func visibleText(t *testing.T, s *Store, conv string) string {
	t.Helper()
	msgs, _, err := s.Messages(conv, 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Content + "\n")
	}
	return b.String()
}

func TestRegenerateSupersedesTheAnswerEverywhere(t *testing.T) {
	s, bot, question, run := reviseFixture(t, "what is the capital", "zanzibarish answer")
	if check, _ := s.reviseCheck(bot.DMConversationID); check.Regenerate != "ok" || check.Edit != "ok" || check.MessageID != question.ID {
		t.Fatalf("check: %+v", check)
	}
	next, err := s.Regenerate(bot.DMConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if next.TriggerMessageID != question.ID || next.ParentRunID != run.ID || next.Status != "queued" {
		t.Fatalf("run: %+v", next)
	}
	text := visibleText(t, s, bot.DMConversationID)
	if strings.Contains(text, "zanzibarish") || !strings.Contains(text, "what is the capital") {
		t.Fatalf("timeline: %q", text)
	}
	if found, _ := s.SearchAll("zanzibarish", "messages", 10); len(found.Messages) != 0 {
		t.Fatalf("search still finds it: %+v", found.Messages)
	}
	revs, err := s.Revisions(bot.DMConversationID)
	if err != nil || len(revs) != 1 || revs[0].Reason != reviseRegenerated || revs[0].ReplacedBy != question.ID || revs[0].Messages[0].Content != "zanzibarish answer" {
		t.Fatalf("revisions %+v %v", revs, err)
	}
	// A second regenerate waits for the new run to finish, then works on the leaf.
	if _, err = s.Regenerate(bot.DMConversationID); !errors.Is(err, errReviseRunActive) {
		t.Fatalf("active run: %v", err)
	}
	finishWithAnswer(t, s, bot, next, "second answer")
	if again, err := s.Regenerate(bot.DMConversationID); err != nil || again.ParentRunID != next.ID {
		t.Fatalf("second regenerate %+v %v", again, err)
	}
}

func TestEditSupersedesTheExchange(t *testing.T) {
	s, bot, question, _ := reviseFixture(t, "draft wording quokka", "answer to quokka")
	if _, err := s.beginEdit(bot.DMConversationID, "someone-else"); !errors.Is(err, errReviseNotLatest) {
		t.Fatalf("not latest: %v", err)
	}
	revision, err := s.beginEdit(bot.DMConversationID, question.ID)
	if err != nil {
		t.Fatal(err)
	}
	text := visibleText(t, s, bot.DMConversationID)
	if strings.Contains(text, "quokka") {
		t.Fatalf("timeline keeps the old exchange: %q", text)
	}
	if found, _ := s.SearchAll("quokka", "messages", 10); len(found.Messages) != 0 {
		t.Fatalf("search: %+v", found.Messages)
	}
	m, _, _, err := s.AddUserRuns(bot.DMConversationID, "better wording", "c-new", []runSpec{{BotID: bot.ID, Model: "model"}})
	if err != nil {
		t.Fatal(err)
	}
	s.finishEdit(revision, m.ID)
	revs, _ := s.Revisions(bot.DMConversationID)
	if len(revs) != 1 || revs[0].Reason != reviseEdited || revs[0].ReplacedBy != m.ID || len(revs[0].Messages) != 2 {
		t.Fatalf("revisions: %+v", revs)
	}
}

func TestReviseRefusesRunsThatActedOutsideTheChat(t *testing.T) {
	s, bot, question, run := reviseFixture(t, "send the mail", "sent")
	toolCall(t, s, bot, run, "1", "web_search")
	toolCall(t, s, bot, run, "1b", "send_message")
	if check, _ := s.reviseCheck(bot.DMConversationID); check.Regenerate != "ok" {
		t.Fatalf("read-only tool blocked: %+v", check)
	}
	toolCall(t, s, bot, run, "2", "computer_action")
	if check, _ := s.reviseCheck(bot.DMConversationID); check.Regenerate != "has_effects" || check.Edit != "has_effects" {
		t.Fatalf("effects allowed: %+v", check)
	}
	if _, err := s.Regenerate(bot.DMConversationID); !errors.Is(err, errReviseHasEffects) {
		t.Fatalf("regenerate: %v", err)
	}
	if _, err := s.beginEdit(bot.DMConversationID, question.ID); !errors.Is(err, errReviseHasEffects) {
		t.Fatalf("edit: %v", err)
	}
	if !strings.Contains(visibleText(t, s, bot.DMConversationID), "sent") {
		t.Fatal("refused revise still removed messages")
	}
}

func TestReviseOnlyInDirectChats(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, _ := s.CreateBot("a", "", "m")
	b, _ := s.CreateBot("b", "", "m")
	g, _ := s.CreateGroup("g", []string{a.ID, b.ID})
	if check, _ := s.reviseCheck(g.ID); check.Edit != "not_direct_chat" {
		t.Fatalf("group: %+v", check)
	}
}

func toolCall(t *testing.T, s *Store, bot Bot, run Run, id, name string) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO tool_activities(conversation_id,bot_id,run_id,call_id,name,status,started_at,updated_at) VALUES(?,?,?,?,?,'completed',?,?)`, bot.DMConversationID, bot.ID, run.ID, id, name, now(), now()); err != nil {
		t.Fatal(err)
	}
}

func TestReviseChecksDescendantRuns(t *testing.T) {
	s, bot, _, run := reviseFixture(t, "plan the trip", "planned")
	child := Run{ID: "child-run"}
	if _, err := s.db.Exec(`INSERT INTO runs(id,conversation_id,bot_id,status,parent_run_id,model,kind,queue_seq,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		child.ID, bot.DMConversationID, bot.ID, "completed", run.ID, "model", "", 99, now(), now()); err != nil {
		t.Fatal(err)
	}
	toolCall(t, s, bot, child, "c1", "computer_action")
	if check, _ := s.reviseCheck(bot.DMConversationID); check.Regenerate != "has_effects" {
		t.Fatalf("descendant effect missed: %+v", check)
	}
}
