package app

import (
	"context"
	"strings"
	"testing"

	"github.com/JackZhao98/tofibot/internal/runtime"
)

// A member message to a Bot already working in the group is steered into its
// running turn through the same ingress as a person message: no parallel
// run, rendered as member guidance, and the sender gets a recap at turn end.
func TestBotMessageSteersIntoWorkingTurnAndRecapsSender(t *testing.T) {
	s, c, recipient := steerFixture(t, true)
	var senderID string
	if err := s.store.db.QueryRow(`SELECT bot_id FROM members WHERE conversation_id=? AND bot_id<>?`, c.ID, recipient.BotID).Scan(&senderID); err != nil {
		t.Fatal(err)
	}
	// The sender's own running turn in the same group.
	senderRun := Run{ID: newID(), ConversationID: c.ID, BotID: senderID, Status: "running", Kind: runKindGroupChat, OriginConversationID: c.ID, CreatedAt: now(), UpdatedAt: now()}
	if _, err := s.store.db.Exec(`INSERT INTO runs(id,conversation_id,bot_id,status,model,kind,origin_conversation_id,queue_seq,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		senderRun.ID, c.ID, senderID, "running", "model", runKindGroupChat, c.ID, 99, senderRun.CreatedAt, senderRun.UpdatedAt); err != nil {
		t.Fatal(err)
	}
	var drained string
	s.engine = steeringReviewEngine(func(ctx context.Context, req runtime.Request) (runtime.Result, error) {
		_, children, err := s.store.AddGroupDelegations(c.ID, senderID, []string{recipient.BotID}, senderRun.ID, "Use the newer figures.")
		if err != nil {
			t.Fatal(err)
		}
		if len(children) != 1 || children[0].ID != recipient.ID || children[0].Status != "running" {
			t.Fatalf("message was not steered into the working turn: %+v", children)
		}
		drained, _ = drain(req)
		return runtime.Result{Content: "Done with the newer figures."}, nil
	})
	s.execute(c, recipient)
	if !strings.Contains(drained, "[message from a member Bot]") || !strings.Contains(drained, "Use the newer figures.") {
		t.Fatalf("boundary read: %q", drained)
	}
	if strings.Contains(drained, "[new message from the person]") {
		t.Fatalf("member guidance rendered as the person: %q", drained)
	}
	runs, _ := s.store.Runs(c.ID)
	for _, r := range runs {
		if r.BotID == recipient.BotID && r.ID != recipient.ID {
			t.Fatalf("a parallel run was made for the recipient: %+v", r)
		}
	}
	var body string
	var wakes int
	if err := s.store.db.QueryRow(`SELECT body,wakes FROM bot_inbox WHERE bot_id=? AND kind='task_result'`, senderID).Scan(&body, &wakes); err != nil {
		t.Fatalf("no recap for the sender: %v", err)
	}
	if wakes != 1 || !strings.Contains(body, "Done with the newer figures.") {
		t.Fatalf("recap body=%q wakes=%d", body, wakes)
	}
}

// A member message to an idle Bot still starts its own run as before.
func TestBotMessageToIdleBotStartsRun(t *testing.T) {
	s, c, recipient := steerFixture(t, true)
	var senderID string
	if err := s.store.db.QueryRow(`SELECT bot_id FROM members WHERE conversation_id=? AND bot_id<>?`, c.ID, recipient.BotID).Scan(&senderID); err != nil {
		t.Fatal(err)
	}
	senderRun := Run{ID: newID(), ConversationID: c.ID, BotID: senderID, Status: "running", Kind: runKindGroupChat, OriginConversationID: c.ID, CreatedAt: now(), UpdatedAt: now()}
	if _, err := s.store.db.Exec(`INSERT INTO runs(id,conversation_id,bot_id,status,model,kind,origin_conversation_id,queue_seq,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		senderRun.ID, c.ID, senderID, "running", "model", runKindGroupChat, c.ID, 99, senderRun.CreatedAt, senderRun.UpdatedAt); err != nil {
		t.Fatal(err)
	}
	// The recipient's fixture run is only queued, not working: no steer.
	_, children, err := s.store.AddGroupDelegations(c.ID, senderID, []string{recipient.BotID}, senderRun.ID, "Please check this.")
	if err != nil {
		t.Fatal(err)
	}
	if len(children) != 1 || children[0].Status != "queued" || children[0].ID == recipient.ID {
		t.Fatalf("idle recipient did not get its own run: %+v", children)
	}
	var n int
	if err := s.store.db.QueryRow(`SELECT COUNT(*) FROM bot_inbox WHERE kind='bot_message'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("bot_message rows=%d %v", n, err)
	}
}
