package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/JackZhao98/tofibot/internal/paths"
	"github.com/JackZhao98/tofibot/internal/provider"
	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

func TestRunHooksRefuseWithoutDispatchOrLeakingErrors(t *testing.T) {
	paths.SetTofiHome(t.TempDir())
	for _, mode := range []string{"error", "panic", "policy"} {
		t.Run(mode, func(t *testing.T) {
			p := &toolsThenDone{n: 1}
			e := &engine{provider: p, model: "test-model"}
			var order []string
			var stored ToolEvent
			want := "tool_hook_blocked"
			calls := 0
			r, err := e.Run(t.Context(), Request{RunID: "hooks", Messages: []Message{{Role: "user", Content: "go"}},
				Tools: []Tool{{Name: "work", Execute: func(context.Context, json.RawMessage) (string, error) {
					calls++
					return "", nil
				}}},
				OnToolEvent: func(ev ToolEvent) error {
					order = append(order, ev.Status)
					stored = ev
					return nil
				},
				Hooks: &Hooks{
					BeforeTool: func(_ context.Context, ev ToolEvent) error {
						order = append(order, "before")
						if ev.Name != "work" || ev.CallID != "call-1" || ev.Status != "running" || ev.Arguments != "{}" || ev.Risk == "" {
							t.Fatalf("before=%+v", ev)
						}
						switch mode {
						case "panic":
							panic("private failure")
						case "policy":
							want = "policy_denied"
							o := tooloutcome.New(tooloutcome.Denied, want, "not_executed", "Refused by policy.", "explain_blocker")
							o.Detail = &tooloutcome.Detail{Code: "original"}
							return o.Err()
						}
						return errors.New("private failure")
					},
					AfterTool: func(_ context.Context, ev ToolEvent) {
						order = append(order, "after")
						if ev.Status != "failed" || ev.Outcome == nil || ev.Outcome.Code != want || ev.Outcome.Certainty != "not_executed" {
							t.Fatalf("after=%+v", ev)
						}
						ev.Outcome.Code = "edited"
						if ev.Outcome.Detail != nil {
							ev.Outcome.Detail.Code = "edited"
						}
						panic("observer failed")
					},
					OnFinish: func(_ context.Context, result Result, err error) {
						order = append(order, "finish")
						if err != nil || result.Content != "done" {
							t.Fatalf("result=%+v err=%v", result, err)
						}
						panic("observer failed")
					},
				},
			})
			if err != nil || r.Content != "done" || calls != 0 || !slices.Equal(order, []string{"queued", "running", "before", "failed", "after", "finish"}) {
				t.Fatalf("result=%+v err=%v calls=%d order=%v", r, err, calls, order)
			}
			msgs := p.requests[1].Messages
			last := msgs[len(msgs)-1]
			if !last.ToolFailed || !strings.Contains(last.Content, want) || strings.Contains(last.Content, "private") || stored.Outcome.Code != want || last.ToolOutcome.Code != want {
				t.Fatalf("model=%+v event=%+v", last, stored)
			}
			if mode == "policy" && (stored.Outcome.Detail.Code != "original" || last.ToolOutcome.Detail.Code != "original") {
				t.Fatal("observer changed the recorded refusal")
			}
		})
	}
}

func TestRunHooksObserveResumeOnce(t *testing.T) {
	paths.SetTofiHome(t.TempDir())
	e := &engine{provider: &suspensionBatchProvider{}, model: "test-model"}
	var checkpoint json.RawMessage
	var seen []string
	var before, stale, fresh int
	req := Request{RunID: "hook-resume", BotID: "bot", Messages: []Message{{Role: "user", Content: "work"}},
		Tools: suspensionTools(&before, &stale, &fresh),
		Hooks: &Hooks{
			BeforeTool: func(_ context.Context, ev ToolEvent) error {
				seen = append(seen, ev.Name+":before")
				return nil
			},
			AfterTool: func(_ context.Context, ev ToolEvent) { seen = append(seen, ev.Name+":"+ev.Status) },
			OnFinish:  func(_ context.Context, r Result, err error) { seen = append(seen, "finish:"+r.Content) },
		},
		OnSuspend: func(_ string, raw json.RawMessage) error { checkpoint = raw; return nil },
	}
	first, err := e.Run(t.Context(), req)
	if err != nil || !first.Suspended || !slices.Equal(seen, []string{"before:before", "before:completed", "ask:before"}) {
		t.Fatalf("paused=%+v err=%v seen=%v", first, err, seen)
	}
	seen = nil
	req.Continuation, req.ResumeResult = checkpoint, "continue"
	last, err := e.Run(t.Context(), req)
	if err != nil || last.Suspended || !slices.Equal(seen, []string{"ask:completed", "stale:failed", "fresh:before", "fresh:completed", "finish:final"}) {
		t.Fatalf("resumed=%+v err=%v seen=%v", last, err, seen)
	}
}

func TestRunHooksSettleEndTurnTailAndKeepUsage(t *testing.T) {
	paths.SetTofiHome(t.TempDir())
	p := &stepProvider{steps: []func(func(provider.StreamDelta)) *provider.ChatResponse{
		func(func(provider.StreamDelta)) *provider.ChatResponse {
			return &provider.ChatResponse{Usage: provider.Usage{InputTokens: 22, OutputTokens: 6}, ToolCalls: []provider.ToolCall{
				{ID: "one", Name: "finish", Arguments: "{}"}, {ID: "two", Name: "finish", Arguments: "{}"},
			}}
		},
	}}
	e := &engine{provider: p, model: "test-model"}
	var ended int
	var events []ToolEvent
	var finished Result
	var last json.RawMessage
	r, err := e.Run(t.Context(), Request{RunID: "turn", Messages: []Message{{Role: "user", Content: "task"}},
		Tools: []Tool{finishingTool(&ended)},
		Hooks: &Hooks{
			AfterTool: func(_ context.Context, ev ToolEvent) { events = append(events, ev) },
			OnFinish:  func(_ context.Context, result Result, _ error) { finished = result },
		},
		OnCheckpoint: func(_ string, raw json.RawMessage) error { last = raw; return nil },
	})
	if err != nil || !r.TurnEnded || ended != 1 || r.InputTokens != 22 || r.OutputTokens != 6 || r != finished || len(p.requests) != 1 {
		t.Fatalf("result=%+v finished=%+v err=%v calls=%d", r, finished, err, ended)
	}
	if len(events) != 2 || events[0].Status != "completed" || events[1].Status != "failed" || events[1].Outcome == nil || events[1].Outcome.Code != "batch_skipped" {
		t.Fatalf("events=%+v", events)
	}
	c, err := BoundaryCheckpoint(last, "turn", "")
	if err != nil || len(c.SkippedToolCalls) != 0 {
		t.Fatalf("unresolved tail: %+v err=%v", c, err)
	}
}

func TestRunHookFinishKeepsCallbackFailure(t *testing.T) {
	paths.SetTofiHome(t.TempDir())
	e := &engine{provider: &toolsThenDone{n: 1}, model: "test-model"}
	want := errors.New("persistence failed")
	var finishErr error
	var observed bool
	_, err := e.Run(t.Context(), Request{RunID: "fail", Messages: []Message{{Role: "user", Content: "task"}},
		Tools: []Tool{{Name: "work", Execute: func(context.Context, json.RawMessage) (string, error) { return "ok", nil }}},
		OnToolEvent: func(ev ToolEvent) error {
			if ev.Status == "completed" {
				return want
			}
			return nil
		},
		Hooks: &Hooks{
			AfterTool: func(context.Context, ToolEvent) { observed = true },
			OnFinish:  func(_ context.Context, _ Result, err error) { finishErr = err; panic("observer") },
		},
	})
	if !errors.Is(err, want) || !errors.Is(finishErr, want) || observed {
		t.Fatalf("run=%v finish=%v observed=%t", err, finishErr, observed)
	}
}
