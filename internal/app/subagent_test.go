package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func spawnArgs(t *testing.T, f taskFix, c Conversation, run Run, args map[string]any) (map[string]any, error) {
	t.Helper()
	out, err := call(t, f.tool(c, run, "spawn_subagent"), args)
	if err != nil {
		return nil, err
	}
	var receipt map[string]any
	if err := json.Unmarshal([]byte(out), &receipt); err != nil {
		t.Fatalf("receipt %q: %v", out, err)
	}
	return receipt, nil
}

func TestSpawnSubagentHiddenRunBesideParent(t *testing.T) {
	f := newTaskFix(t)
	root := f.running(f.g.ID, f.a)
	receipt, err := spawnArgs(t, f, f.g, root, map[string]any{"task": "Research three prices", "title": "prices", "tools": []string{"web_search"}, "timeout_seconds": 600})
	if err != nil {
		t.Fatal(err)
	}
	childID, _ := receipt["subagent_run_id"].(string)
	child, err := f.s.GetRun(childID)
	if err != nil {
		t.Fatal(err)
	}
	if child.Kind != runKindSubagent || child.BotID != f.a.ID || child.ParentRunID != root.ID || child.OriginConversationID != f.g.ID {
		t.Fatalf("child %+v", child)
	}
	conv, err := f.s.GetConversation(child.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if conv.UserVisible {
		t.Fatal("subagent conversation must stay out of the sidebar")
	}
	// No new Bot was persisted.
	if n := f.count(`SELECT COUNT(*) FROM bots`); n != 3 {
		t.Fatalf("bots=%d want 3", n)
	}
	// It starts beside the still-running parent and does not take the lane.
	if f.s.runOrderBlocked(child) {
		t.Fatal("subagent blocked behind its parent")
	}
	allow, deadline, ok := f.s.subagentSpec(child.ID)
	if !ok || len(allow) != 1 || allow[0] != "web_search" || deadline.IsZero() {
		t.Fatalf("spec allow=%v deadline=%v ok=%v", allow, deadline, ok)
	}
	// Leaf rule: a subagent gets no spawn/delegate tool.
	for _, tool := range f.srv.tools(conv, child) {
		if tool.Name == "spawn_subagent" {
			t.Fatal("subagent can spawn")
		}
	}
	filtered := filterSubagentTools([]Tool{{Name: "web_search"}, {Name: "delegate"}, {Name: "shell"}}, allow)
	if len(filtered) != 1 || filtered[0].Name != "web_search" {
		t.Fatalf("filtered %+v", filtered)
	}
}

func TestSpawnSubagentConcurrencyCapAndValidation(t *testing.T) {
	f := newTaskFix(t)
	root := f.running(f.g.ID, f.a)
	for i := 0; i < maxSubagentsPerBot; i++ {
		if _, err := spawnArgs(t, f, f.g, root, map[string]any{"task": "part"}); err != nil {
			t.Fatal(err)
		}
	}
	_, err := spawnArgs(t, f, f.g, root, map[string]any{"task": "one too many"})
	if codeOf(err) != "subagent_concurrency_limit" {
		t.Fatalf("err=%v", err)
	}
	if _, err := spawnArgs(t, f, f.g, root, map[string]any{"task": "  "}); codeOf(err) != "subagent_brief_required" {
		t.Fatalf("err=%v", err)
	}
	if _, err := spawnArgs(t, f, f.g, root, map[string]any{"task": "x", "timeout_seconds": 99999}); codeOf(err) != "subagent_timeout_range" {
		t.Fatalf("err=%v", err)
	}
}

func TestSubagentResultReturnsToOrigin(t *testing.T) {
	f := newTaskFix(t)
	root := f.running(f.g.ID, f.a)
	receipt, err := spawnArgs(t, f, f.g, root, map[string]any{"task": "Research"})
	if err != nil {
		t.Fatal(err)
	}
	childID, _ := receipt["subagent_run_id"].(string)
	child, _ := f.s.GetRun(childID)
	f.start(child.ID)
	// Parent turn ends; the subagent publishes its result in the hidden trace.
	if ok, err := f.s.SetRunStatus(root.ID, "done", ""); err != nil || !ok {
		t.Fatalf("finish root: %v %v", ok, err)
	}
	result := Message{ID: newID(), ConversationID: child.ConversationID, Role: "assistant", SenderBotID: f.a.ID, RunID: child.ID, Content: "Three prices found.", CreatedAt: now()}
	tx, err := f.s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	var seq int64
	if err := tx.QueryRow(nextMessageSeqSQL, child.ConversationID, child.ConversationID, streamDraftActive).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO messages(id,conversation_id,seq,role,kind,sender_bot_id,run_id,content,created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		result.ID, child.ConversationID, seq, "assistant", "", f.a.ID, child.ID, result.Content, result.CreatedAt); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`UPDATE runs SET status='done' WHERE id=?`, child.ID); err != nil {
		t.Fatal(err)
	}
	done, _ := scanRun(tx.QueryRow(`SELECT id,conversation_id,bot_id,status,error,parent_run_id,model,kind,origin_conversation_id,trigger_message_id,queue_seq,created_at,updated_at FROM runs WHERE id=?`, child.ID))
	followup, created, err := scheduleDirectMessageFollowupTx(tx, done, result)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if !created || followup.ConversationID != f.g.ID || followup.BotID != f.a.ID || followup.Kind != runKindFollowup {
		t.Fatalf("followup %+v created=%v", followup, created)
	}
	if !strings.Contains(result.Content, "prices") {
		t.Fatal("result anchor lost")
	}
}
