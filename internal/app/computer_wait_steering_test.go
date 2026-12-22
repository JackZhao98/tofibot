package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/JackZhao98/tofibot/internal/runtime"
)

// Keep a different Bot in control for the entire run. A real inbox message
// must free the waiting tool and the rest of its batch without a guest action.
func TestSteerWhileQueuedForComputer(t *testing.T) {
	for _, kind := range []string{"browser", "personal"} {
		t.Run(kind, func(t *testing.T) {
			f := newTaskFix(t)
			r := f.running(f.g.ID, f.a)
			holder := Run{BotID: f.b.ID, ID: "holder"}
			var tools []Tool
			var call reviewCall
			var queueSize func() int
			var undisturbed func() bool
			switch kind {
			case "browser":
				g := f.withGuest()
				if err := f.srv.waitComputerOwner(t.Context(), holder); err != nil {
					t.Fatal(err)
				}
				defer f.srv.releaseComputerOwner(holder.BotID, holder.ID)
				tools = f.srv.browserEngineTools(r, func(context.Context) {}, Tool{})
				call = reviewCall{"browser_wait_for", `{"seconds":15}`}
				queueSize = func() int {
					f.srv.computerOwnerMu.Lock()
					defer f.srv.computerOwnerMu.Unlock()
					return len(f.srv.desktopWaiters)
				}
				undisturbed = func() bool { return f.srv.ownsComputer(holder) && g.calls("browser.mcp") == 0 }
			case "personal":
				mac := newFakeComputer("mac-a")
				if err := f.srv.RegisterComputer(mac, "Mac", ""); err != nil {
					t.Fatal(err)
				}
				slot := f.srv.slotFor(mac.ID())
				release, err := slot.acquire(t.Context(), holder.BotID, holder.ID)
				if err != nil {
					t.Fatal(err)
				}
				defer release()
				tools = []Tool{{Name: "personal_read", Execute: func(ctx context.Context, _ json.RawMessage) (string, error) {
					return f.srv.computerActionOn(ctx, r, mac.ID(), "files.list", json.RawMessage(`{}`))
				}}}
				call = reviewCall{"personal_read", `{}`}
				queueSize = func() int { return queued(slot) }
				undisturbed = func() bool { return slot.holder() == holder.BotID && mac.calls.Load() == 0 }
			}

			wake, stop := f.s.watchSteering(r.ID)
			defer stop()
			engine := reviewBatchEngine(t, [][]reviewCall{{call, call}}, 0)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			var failed []runtime.ToolEvent
			reads := 0
			go func() {
				_, err := engine.Run(ctx, runtime.Request{
					RunID: r.ID, BotID: r.BotID, Tools: tools, Messages: []runtime.Message{{Role: "user", Content: "Synthetic request"}},
					Steer: wake, SteerPending: func() bool { return f.s.steerPending(r.ID) },
					DrainInbox: func(int) (string, bool, error) {
						rows, err := f.s.drainInboxForRun(r, maxInjectionsPerRun)
						if err != nil || len(rows) == 0 {
							return "", false, err
						}
						reads += len(rows)
						return rows[0].Body, true, nil
					},
					OnToolEvent: func(ev runtime.ToolEvent) error {
						if ev.Status == "failed" {
							failed = append(failed, ev)
						}
						return nil
					},
				})
				done <- err
			}()
			for queueSize() == 0 {
				select {
				case err := <-done:
					t.Fatalf("run ended before queueing: %v %+v", err, failed)
				case <-ctx.Done():
					t.Fatal("tool did not enter the queue")
				case <-time.After(time.Millisecond):
				}
			}
			sendWhileWorking(t, f.srv, f.g, r, "Change direction.", "steer-queue")
			if err := <-done; err != nil || reads != 1 || len(failed) != 2 || queueSize() != 0 || !undisturbed() {
				t.Fatalf("err=%v reads=%d failures=%+v queued=%d undisturbed=%v", err, reads, failed, queueSize(), undisturbed())
			}
			for _, ev := range failed {
				if ev.Outcome == nil || ev.Outcome.Code != "batch_skipped" || ev.Outcome.Certainty != "not_executed" {
					t.Fatalf("unexpected outcome %+v", ev)
				}
			}
		})
	}
}
