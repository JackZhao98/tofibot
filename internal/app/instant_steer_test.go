package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JackZhao98/tofibot/internal/runtime"
)

func TestInstantSteerCommittedWakeAndDelivery(t *testing.T) {
	s, c, old := steerFixture(t, false)
	other, done := s.store.watchSteering("another-run")
	defer done()
	s.engine = steeringReviewEngine(func(ctx context.Context, req runtime.Request) (runtime.Result, error) {
		if req.Steer == nil || req.SteerPending == nil || req.SteerPending() {
			t.Fatal("wrong initial wake state")
		}
		spec := []runSpec{{BotID: old.BotID, Model: old.Model}}
		if _, _, _, err := s.store.AddUserRunsWithAttachments(c.ID, "rolled back", "invalid", spec, []string{"missing"}); err == nil || len(req.Steer) != 0 || req.SteerPending() {
			t.Fatalf("an uncommitted message woke the run: %v", err)
		}
		req.OnThinking("previous headline")
		req.OnThinking(" and trailing delta")
		req.OnDelta("obsolete partial")
		m, _, _ := sendWhileWorking(t, s, c, old, "First addition.", "first")
		sendWhileWorking(t, s, c, old, "Second addition.", "second")
		if len(req.Steer) != 1 || !req.SteerPending() || len(other) != 0 || ctx.Err() != nil {
			t.Fatal("committed inputs did not coalesce on just the active run")
		}
		<-req.Steer
		sendWhileWorking(t, s, c, old, "First addition.", "first")
		if len(req.Steer) != 0 {
			t.Fatal("a duplicate POST woke the run")
		}
		// Explicit delivery still wakes a model even if no tool can be interrupted.
		w := httptest.NewRecorder()
		s.routeQueuedMessage(w, httptest.NewRequest(http.MethodPost, "/", nil), c, m.ID, "steer")
		if w.Code != http.StatusOK || len(req.Steer) != 1 || !strings.Contains(w.Body.String(), `"interrupted":false`) {
			t.Fatalf("deliver now: %d %s", w.Code, w.Body.String())
		}
		req.OnStreamReset()
		text, err := drain(req)
		if err != nil || !strings.Contains(text, "First addition.") || !strings.Contains(text, "Second addition.") || req.SteerPending() {
			t.Fatalf("boundary delivery = %q, %v", text, err)
		}
		req.OnThinking("new headline")
		if events := eventsOfType(t, s.store, c.ID, "thinking"); len(events) != 1 || events[0]["text"] != "new headline" {
			t.Fatalf("previous headline leaked through reset: %v", events)
		}
		if next, err := drain(req); err != nil || next != "" {
			t.Fatalf("delivered twice: %q, %v", next, err)
		}
		return runtime.Result{Content: "Updated."}, nil
	})
	s.execute(c, old)
	if got, err := s.store.GetRun(old.ID); err != nil || got.Status != "done" {
		t.Fatalf("steered run did not finish: %+v %v", got, err)
	}
	if _, ok := s.store.steerWakes.Load(old.ID); ok {
		t.Fatal("ended run retained a wake listener")
	}
}

func TestInstantSteerResetsStructuredOwner(t *testing.T) {
	p := &holdProbe{}
	st := newMessageStreamer(p.state(func() bool { return false }))
	feedSay(st, 0)
	if !st.state.owns("c") {
		t.Fatal("no initial streamed draft")
	}
	st.Reset()
	p.raw.Reset()
	st.state.show("c", "Updated.")
	if got := p.raw.String(); got != "Updated." {
		t.Fatalf("replacement with a reused call ID: %q", got)
	}
}

func TestInstantSteerRejectsStaleHints(t *testing.T) {
	s, c, old := steerFixture(t, true)
	if ok, err := s.store.SetRunStatus(old.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	wake, done := s.store.watchSteering(old.ID)
	defer done()
	m, _, err := s.store.AddMessage(c.ID, "user", "", "", "A clarification.", "triaged")
	if err != nil {
		t.Fatal(err)
	}
	if _, queued, err := s.store.steerTriagedMessage(Run{ConversationID: c.ID, TriggerMessageID: m.ID}, old.BotID); err != nil || !queued || len(wake) != 1 || !s.store.steerPending(old.ID) {
		t.Fatalf("triaged input did not wake target: %v %v", queued, err)
	}
	if _, err := s.store.WithdrawQueuedMessage(c.ID, m.ID); err != nil || s.store.steerPending(old.ID) {
		t.Fatalf("a withdrawal left an actionable hint: %v", err)
	}
	sendWhileWorking(t, s, c, old, "New question.", "new")
	if err := s.store.recordMessageAnswer(old.ID, "answer", "An existing answer."); err != nil || s.store.steerPending(old.ID) {
		t.Fatalf("an already published answer was preemptible: %v", err)
	}
}

func TestInstantSteerBacklogDoesNotHideUserOrReadyWait(t *testing.T) {
	s, c, old := steerFixture(t, false)
	if ok, err := s.store.SetRunStatus(old.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	waitFor := queueRun(t, s.store, c.ID, old.BotID, "", "")
	tx, err := s.store.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for range maxDrainRows + maxInjectionsPerRun + 1 {
		if err := addInboxTx(tx, InboxItem{BotID: old.BotID, ConversationID: c.ID, Kind: inboxTaskQuestion, AfterRun: waitFor.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if err := addInboxTx(tx, InboxItem{BotID: old.BotID, ConversationID: c.ID, Kind: inboxWaitResult, WaitGroup: "ready", ParentRun: old.ID}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	m, _, _ := sendWhileWorking(t, s, c, old, "Pause before sending.", "priority")
	rows, err := s.store.drainInboxForRun(old, 1)
	if err != nil || len(rows) != 2 || rows[0].WaitGroup != "ready" || rows[1].Anchor != m.ID {
		t.Fatalf("boundary read = %+v %v", rows, err)
	}
}
