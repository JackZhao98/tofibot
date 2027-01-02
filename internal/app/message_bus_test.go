package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// A pinned address lands on the named run even when a newer steerable run of
// the same Bot exists; the old latest-run behavior is only for Bot addresses.
func TestAddressedSteerLandsOnNamedRunNotLatest(t *testing.T) {
	s, c, old := steerFixture(t, false)
	if ok, err := s.store.SetRunStatus(old.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	newer := queueRun(t, s.store, c.ID, old.BotID, "", "")
	if ok, err := s.store.SetRunStatus(newer.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	_, runs, queued, _, err := s.store.addUserRunsSteering(c.ID, "For the first task only.", "addr-1",
		[]runSpec{{BotID: old.BotID, Model: old.Model, Address: messageAddress{RunID: old.ID}}}, nil)
	if err != nil || len(runs) != 0 || len(queued) != 1 || queued[0].RunID != old.ID {
		t.Fatalf("addressed delivery: runs=%+v queued=%+v err=%v", runs, queued, err)
	}
	if s.store.unreadSteerCount(newer.ID) != 0 {
		t.Fatal("message leaked into the latest run")
	}
}

// A pinned address that ended fails instead of retargeting or starting a turn.
func TestAddressedSteerToEndedRunFails(t *testing.T) {
	s, c, old := steerFixture(t, false)
	if ok, err := s.store.SetRunStatus(old.ID, "done", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	_, _, _, _, err := s.store.addUserRunsSteering(c.ID, "Too late.", "addr-2",
		[]runSpec{{BotID: old.BotID, Model: old.Model, Address: messageAddress{RunID: old.ID}}}, nil)
	if !errors.Is(err, errSteerTargetChanged) {
		t.Fatalf("want steer target changed, got %v", err)
	}
	if runs, err := s.store.Runs(c.ID); err != nil || len(runs) != 1 {
		t.Fatalf("failed address started a turn: %+v %v", runs, err)
	}
}

// Task addresses resolve through the holder run; unknown and conflicting
// addresses are refused with distinct errors.
func TestResolveSteerAddressTaskAndConflicts(t *testing.T) {
	s, c, old := steerFixture(t, false)
	if ok, err := s.store.SetRunStatus(old.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	taskID := newID()
	if _, err := s.store.db.Exec(`INSERT INTO work_items(id,conversation_id,bot_id,kind,title,description,status,created_at,updated_at,assigner_kind,assigner_bot_id,assignee_run_id,work_conversation_id)
		VALUES(?,?,?,'task','t','','in_progress',?,?,'user','',?,?)`, taskID, c.ID, old.BotID, now(), now(), old.ID, c.ID); err != nil {
		t.Fatal(err)
	}
	resolve := func(addr messageAddress, sender steerSender) (string, string, error) {
		tx, err := s.store.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		return resolveSteerAddressTx(tx, c.ID, addr, sender)
	}
	if runID, botID, err := resolve(messageAddress{TaskID: taskID}, steerSender{Person: true}); err != nil || runID != old.ID || botID != old.BotID {
		t.Fatalf("task address: %s %s %v", runID, botID, err)
	}
	if _, _, err := resolve(messageAddress{TaskID: "missing"}, steerSender{Person: true}); !errors.Is(err, errAddressNotFound) {
		t.Fatalf("missing task: %v", err)
	}
	if _, _, err := resolve(messageAddress{TaskID: taskID, RunID: "other"}, steerSender{Person: true}); !errors.Is(err, errAddressAmbiguous) {
		t.Fatalf("conflicting address: %v", err)
	}
	if _, _, err := resolve(messageAddress{BotID: "someone-else", RunID: old.ID}, steerSender{Person: true}); !errors.Is(err, errAddressAmbiguous) {
		t.Fatalf("bot mismatch: %v", err)
	}
}

// Permission tiers: a Bot steers work it gave, never itself or a peer's
// unrelated run; the person steers anything steerable.
func TestSteerPermissionTiers(t *testing.T) {
	s, c, old := steerFixture(t, true)
	if ok, err := s.store.SetRunStatus(old.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	// The peer Bot and a run of its own in the group.
	var peerID string
	if err := s.store.db.QueryRow(`SELECT bot_id FROM members WHERE conversation_id=? AND bot_id<>? LIMIT 1`, c.ID, old.BotID).Scan(&peerID); err != nil {
		t.Fatal(err)
	}
	peerRun := queueRun(t, s.store, c.ID, peerID, runKindGroupChat, "")
	if ok, err := s.store.SetRunStatus(peerRun.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	// Work old gave the peer: a child run under old's run.
	child := queueRun(t, s.store, c.ID, peerID, runKindGroupChat, old.ID)
	if ok, err := s.store.SetRunStatus(child.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	resolve := func(addr messageAddress, sender steerSender) error {
		tx, err := s.store.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		_, _, err = resolveSteerAddressTx(tx, c.ID, addr, sender)
		return err
	}
	giver := steerSender{BotID: old.BotID, RunID: old.ID}
	if err := resolve(messageAddress{RunID: child.ID}, giver); err != nil {
		t.Fatalf("giver steering its delegated run: %v", err)
	}
	if err := resolve(messageAddress{RunID: peerRun.ID}, giver); !errors.Is(err, errSteerForbidden) {
		t.Fatalf("peer unrelated run: %v", err)
	}
	if err := resolve(messageAddress{RunID: old.ID}, giver); !errors.Is(err, errSteerForbidden) {
		t.Fatalf("self steer: %v", err)
	}
	if err := resolve(messageAddress{BotID: peerID}, giver); !errors.Is(err, errSteerForbidden) {
		t.Fatalf("bot-level steer by a Bot: %v", err)
	}
	if err := resolve(messageAddress{RunID: peerRun.ID}, steerSender{Person: true}); err != nil {
		t.Fatalf("person steering any run: %v", err)
	}
}

// The steer tool delivers an inbox row pinned to the exact run, and the
// boundary drain of another run does not take it while that run is active.
func TestSteerToolDeliversToExactRun(t *testing.T) {
	s, c, old := steerFixture(t, true)
	if ok, err := s.store.SetRunStatus(old.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	var peerID string
	if err := s.store.db.QueryRow(`SELECT bot_id FROM members WHERE conversation_id=? AND bot_id<>? LIMIT 1`, c.ID, old.BotID).Scan(&peerID); err != nil {
		t.Fatal(err)
	}
	child := queueRun(t, s.store, c.ID, peerID, runKindGroupChat, old.ID)
	if ok, err := s.store.SetRunStatus(child.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	other := queueRun(t, s.store, c.ID, peerID, runKindGroupChat, "")
	if ok, err := s.store.SetRunStatus(other.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	tool := s.steerTool(c, old)
	args, _ := json.Marshal(map[string]string{"run_id": child.ID, "content": "Narrow it to the second source."})
	out, err := tool.Execute(context.Background(), args)
	if err != nil || out == "" {
		t.Fatalf("steer tool: %s %v", out, err)
	}
	if !s.store.steerPending(child.ID) {
		t.Fatal("addressed run does not see pending steering")
	}
	rows, err := s.store.drainInboxForRun(other, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Kind == inboxSteer {
			t.Fatal("another run drained the addressed steering")
		}
	}
	rows, err = s.store.drainInboxForRun(child, 5)
	if err != nil || len(rows) != 1 || rows[0].Kind != inboxSteer {
		t.Fatalf("addressed drain: %+v %v", rows, err)
	}
	if text := s.store.renderInjection(rows); text == "" {
		t.Fatal("steering rendered empty")
	}
	// A peer with no delegation relation is refused.
	peerTool := s.steerTool(c, other)
	args, _ = json.Marshal(map[string]string{"run_id": old.ID, "content": "Do it my way."})
	if _, err := peerTool.Execute(context.Background(), args); err == nil {
		t.Fatal("unrelated peer steering was accepted")
	}
}
