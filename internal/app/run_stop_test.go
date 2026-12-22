package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/JackZhao98/tofibot/internal/runtime"
)

// Hold the executor past context cancellation so the two observable phases
// cannot collapse into a scheduling race.
type slowStopEngine struct {
	started chan struct{}
	release chan struct{}
}

func (e *slowStopEngine) Run(ctx context.Context, req runtime.Request) (runtime.Result, error) {
	for _, ev := range []runtime.ToolEvent{
		{CallID: "submit", Name: "computer_browser", Arguments: `{"action":"click"}`, Status: "queued"},
		{CallID: "submit", Name: "computer_browser", Status: "running"},
		{CallID: "next", Name: "synthetic_write", Status: "queued"},
	} {
		if err := req.OnToolEvent(ev); err != nil {
			return runtime.Result{}, err
		}
	}
	close(e.started)
	<-ctx.Done()
	<-e.release
	_ = req.OnToolEvent(runtime.ToolEvent{CallID: "submit", Name: "computer_browser", Status: "completed", Result: "late receipt"})
	return runtime.Result{Content: "late completion"}, nil
}

func TestStopHTTPWaitsForExecutorAndPreservesUncertainty(t *testing.T) {
	e := &slowStopEngine{started: make(chan struct{}), release: make(chan struct{})}
	s, err := NewServer(Config{DataDir: t.TempDir(), Engine: e, IsolatedWorkspace: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	b, err := s.store.CreateBot("synthetic", "Synthetic stop fixture.", "test")
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.store.GetConversation(b.DMConversationID)
	if err != nil {
		t.Fatal(err)
	}
	_, r, _, err := s.store.AddUserRun(c.ID, b.ID, "Synthetic submit.", "synthetic-submit")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { s.execute(c, r); close(done) }()
	release := sync.OnceFunc(func() { close(e.release) })
	defer release()
	select {
	case <-e.started:
	case <-time.After(5 * time.Second):
		t.Fatal("runtime never started")
	}
	for range 2 {
		res := httptest.NewRecorder()
		s.run(res, httptest.NewRequest(http.MethodPost, "/api/runs/"+r.ID+"/cancel", nil), r.ID)
		var got Run
		if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &got) != nil || got.Status != "cancelled" || got.StopState != "stopping" {
			t.Fatalf("Stop response=%d %s", res.Code, res.Body.String())
		}
	}
	page, _, err := s.store.RunsPage(c.ID, 5, "", "")
	if err != nil || len(page) != 1 || page[0].StopState != "stopping" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	if err := s.store.RecordToolEvent(c.ID, b.ID, r.ID, runtime.ToolEvent{CallID: "next", Name: "synthetic_write", Status: "running"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("late dispatch was not blocked: %v", err)
	}
	release()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("runtime did not exit")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		got, err := s.store.GetRun(r.ID)
		if err == nil && got.StopState == "unknown" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run=%+v err=%v", got, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for id, certainty := range map[string]string{"submit": "unknown", "next": "not_executed"} {
		a, err := s.store.ToolActivityByCall(c.ID, r.ID, id)
		if err != nil || a.Status != "interrupted" || a.Result != "" || a.Outcome == nil || a.Outcome.Certainty != certainty {
			t.Fatalf("activity=%+v err=%v", a, err)
		}
	}
	if _, err := s.store.RetryRun(r.ID); err == nil {
		t.Fatal("cancelled submit could be replayed")
	}
	var transitions string
	if err = s.store.db.QueryRow(`SELECT group_concat(state, ',') FROM (
		SELECT json_extract(data,'$.stop_state') AS state FROM events
		WHERE type='run' AND json_extract(data,'$.id')=? AND json_extract(data,'$.status')='cancelled' ORDER BY id)`, r.ID).Scan(&transitions); err != nil || transitions != "stopping,unknown" {
		t.Fatalf("stop transitions=%q err=%v", transitions, err)
	}
}

func TestStopRestartAndTimeout(t *testing.T) {
	for _, test := range []struct {
		name, args, wantState, certainty string
		timeout                          bool
	}{
		{"read", `{"action":"read"}`, "", "no_side_effects", false},
		{"write", `{"action":"click"}`, "unknown", "unknown", false},
		{"capture-save", `{"action":"snapshot","save_to":"/workspace/a.png"}`, "unknown", "unknown", false},
		{"timeout", `{"action":"read"}`, "unknown", "no_side_effects", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, c, r := questionFixture(t)
			defer s.Close()
			for _, status := range []string{"queued", "running"} {
				if err := s.RecordToolEvent(c.ID, r.BotID, r.ID, runtime.ToolEvent{CallID: "test", Name: "computer_browser", Arguments: test.args, Status: status}); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.cancelRunTree(r.ID, make(stopBatch)); err != nil {
				t.Fatal(err)
			}
			if test.timeout {
				server := &Server{store: s}
				server.finishStop(r.ID, true)
				server.finishStop(r.ID, false)
			}
			if err := recoverInterruptedRuns(s.db); err != nil {
				t.Fatal(err)
			}
			got, err := s.GetRun(r.ID)
			if err != nil || got.Status != "cancelled" || got.StopState != test.wantState {
				t.Fatalf("run=%+v err=%v", got, err)
			}
			a, err := s.ToolActivityByCall(c.ID, r.ID, "test")
			if err != nil || a.Outcome == nil || a.Outcome.Certainty != test.certainty {
				t.Fatalf("activity=%+v err=%v", a, err)
			}
		})
	}
}

func TestStopHTTPReleasesTakeover(t *testing.T) {
	for _, tc := range []struct {
		name        string
		failRelease bool
		wantState   string
	}{
		{"released", false, ""},
		{"unconfirmed", true, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newHandoverRig(t, "request_takeover", takeoverArgs, nil)
			defer g.s.Close()
			id := controlID(t, g.control("desktop.control.acquire", map[string]any{"handover_question": g.q.ID}))
			g.guest.mu.Lock()
			g.guest.failRelease = tc.failRelease
			g.guest.mu.Unlock()
			if rec := g.post("/api/runs/"+g.run.ID+"/cancel", `{}`); rec.Code != 200 {
				t.Fatalf("stop: %d %s", rec.Code, rec.Body.String())
			}
			deadline := time.Now().Add(3 * time.Second)
			for {
				r, err := g.s.store.GetRun(g.run.ID)
				if err != nil || r.Status != "cancelled" {
					t.Fatalf("stop run=%+v err=%v", r, err)
				}
				if r.StopState == tc.wantState {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("stop state=%q want=%q", r.StopState, tc.wantState)
				}
				time.Sleep(10 * time.Millisecond)
			}
			g.s.computerOwnerMu.Lock()
			held := g.s.computerControls[g.bot.ID] != nil || g.s.computerOwners[g.bot.ID] != ""
			g.s.computerOwnerMu.Unlock()
			if held {
				t.Fatal("settled cancellation retained human control")
			}
			if rec := g.control("desktop.control.input", map[string]any{"control_id": id, "seq": 1, "events": []map[string]any{{"type": "text", "text": "synthetic"}}}); rec.Code != http.StatusConflict {
				t.Fatalf("stale input: %d %s", rec.Code, rec.Body.String())
			}
			if q, err := g.s.store.GetQuestion(g.q.ID); err != nil || q.Status != questionCancelled || g.calls.Load() != 1 {
				t.Fatalf("cancelled takeover question=%+v err=%v calls=%d", q, err, g.calls.Load())
			}
		})
	}
}

func TestStopFollowupWarnsOnlyTheNextTurnForThisBot(t *testing.T) {
	s, c, r := questionFixture(t)
	defer s.Close()
	for _, status := range []string{"queued", "running"} {
		if err := s.RecordToolEvent(c.ID, r.BotID, r.ID, runtime.ToolEvent{CallID: "submit", Name: "computer_browser", Arguments: `{"action":"click"}`, Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CancelRunTree(r.ID); err != nil {
		t.Fatal(err)
	}
	_, next, _, err := s.AddUserRun(c.ID, r.BotID, "Continue.", "next")
	if err != nil || !s.followsUnsettledStop(next) {
		t.Fatalf("missing verification reminder after an interrupted click: %v", err)
	}
	for _, change := range []func(*Run){
		func(r *Run) { r.BotID = "other" },
		func(r *Run) { r.ConversationID = "another" },
		func(r *Run) { r.Kind = runKindSchedule },
		func(r *Run) { r.ParentRunID = "parent" },
	} {
		other := next
		change(&other)
		if s.followsUnsettledStop(other) {
			t.Fatal("unrelated turn inherited a stopped run")
		}
	}
	if err := s.CancelRunTree(next.ID); err != nil {
		t.Fatal(err)
	}
	_, later, _, err := s.AddUserRun(c.ID, r.BotID, "Different work.", "later")
	if err != nil || s.followsUnsettledStop(later) {
		t.Fatalf("clean stop should not carry an older warning: %v", err)
	}
}
