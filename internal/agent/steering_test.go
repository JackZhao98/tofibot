package agent

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JackZhao98/tofibot/internal/provider"
	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

const steeringText = "Change of plan, use the new constraints."

// The channel is only a wakeup. Simulate an independent transactional read,
// including a withdrawal that leaves a stale wakeup behind.
func steeringConfig(t *testing.T) (AgentConfig, func(), *atomic.Bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	t.Cleanup(cancel)
	ch := make(chan struct{}, 1)
	pending := new(atomic.Bool)
	add := func() {
		pending.Store(true)
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return AgentConfig{
		Ctx: ctx, Prompt: "Initial request.", Steer: ch, SteerPending: pending.Load,
		DrainInbox: func(int) (string, bool, error) {
			if pending.Swap(false) {
				return steeringText, true, nil
			}
			return "", false, nil
		},
	}, add, pending
}

func assertSteeredRequest(t *testing.T, p *scriptedProvider) {
	t.Helper()
	if len(p.requests) != 2 {
		t.Fatalf("requests=%d, want 2", len(p.requests))
	}
	msgs := p.requests[1].Messages
	count := 0
	for _, m := range msgs {
		if m.Role == "user" && m.Content == steeringText {
			count++
		}
	}
	if count != 1 || msgs[len(msgs)-1].Content != steeringText {
		t.Fatalf("new instruction was not the last user input exactly once (count=%d)", count)
	}
}

func TestSteerPreemptsOnlyTheCurrentRequest(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "nonstream", true: "stream"}[stream], func(t *testing.T) {
			cfg, add, _ := steeringConfig(t)
			reset, committed, calls := 0, 0, 0
			if stream {
				cfg.OnStreamChunk = func(string, string) {}
			}
			cfg.OnStreamReset = func() { reset++ }
			cfg.OnCheckpoint = func(_ string, snap *Continuation) error {
				if snap.Messages[len(snap.Messages)-1].Content == steeringText {
					committed++
				}
				return nil
			}
			cfg.ExtraTools = []ExtraBuiltinTool{lookupTool(func(context.Context, map[string]any) (string, error) {
				calls++
				return "", nil
			})}
			p := &scriptedProvider{steps: []scriptStep{
				func(ctx context.Context, _ *provider.ChatRequest, delta func(provider.StreamDelta)) (*provider.ChatResponse, error) {
					if delta != nil {
						delta(provider.StreamDelta{Content: "unfinished", ToolCalls: []provider.ToolCallDelta{{Index: 0, Name: "lookup", Arguments: "{"}}})
					}
					add()
					<-ctx.Done()
					// Late success must be billed, never dispatched.
					return &provider.ChatResponse{ToolCalls: []provider.ToolCall{{ID: "stale", Name: "lookup", Arguments: "{}"}}, Usage: provider.Usage{InputTokens: 40}}, nil
				},
				reply(provider.ChatResponse{Content: "updated", Usage: provider.Usage{InputTokens: 20}}),
			}}
			cfg.Provider = p
			got, err := runLoop(t, cfg)
			if err != nil || got.Content != "updated" || calls != 0 || cfg.Ctx.Err() != nil || committed != 1 || (reset == 1) != stream {
				t.Fatalf("result=%+v err=%v dispatch=%d checkpoint=%d reset=%d", got, err, calls, committed, reset)
			}
			assertUsageInvariant(t, got, "test-model", 2, 60, 0)
			assertSteeredRequest(t, p)
		})
	}
}

func TestSteerWakesBothRetryLayers(t *testing.T) {
	original := transientProviderBackoff
	transientProviderBackoff = []time.Duration{time.Minute}
	t.Cleanup(func() { transientProviderBackoff = original })
	for _, kind := range []string{"provider", "after_delta", "retry_after"} {
		t.Run(kind, func(t *testing.T) {
			cfg, add, _ := steeringConfig(t)
			cfg.OnStreamChunk = func(string, string) {}
			retry := &provider.APIError{StatusCode: 503, Body: "server_error"}
			if kind == "retry_after" {
				retry.RetryAfter = 80 * time.Millisecond
			}
			var deadline time.Time
			woken := false
			cfg.Ctx = provider.WithRetryObserver(cfg.Ctx, func(_ int, _ error, _ time.Duration) {
				if !woken {
					woken = true
					add()
				}
			})
			p := &scriptedProvider{steps: []scriptStep{
				func(_ context.Context, _ *provider.ChatRequest, delta func(provider.StreamDelta)) (*provider.ChatResponse, error) {
					if kind == "after_delta" {
						delta(provider.StreamDelta{Content: "partial"})
					}
					deadline = time.Now().Add(retry.RetryAfter)
					return nil, retry
				},
				func(_ context.Context, _ *provider.ChatRequest, _ func(provider.StreamDelta)) (*provider.ChatResponse, error) {
					if !woken || time.Now().Before(deadline) {
						return nil, errors.New("hard retry delay was bypassed")
					}
					return &provider.ChatResponse{Content: "updated"}, nil
				},
			}}
			cfg.Provider = provider.NewRetryProvider(p, provider.RetryConfig{BaseDelay: time.Minute, MaxDelay: time.Minute})
			got, err := runLoop(t, cfg)
			if err != nil || got.Content != "updated" {
				t.Fatalf("result=%+v err=%v", got, err)
			}
			assertSteeredRequest(t, p)
		})
	}
}

func TestSteerUsesRefreshedEstimateAfterCompaction(t *testing.T) {
	for _, kind := range []string{"overflow", "post_tool"} {
		t.Run(kind, func(t *testing.T) {
			cfg, add, pending := steeringConfig(t)
			cfg.Prompt = ""
			cfg.Messages = []provider.Message{
				{Role: "user", Content: strings.Repeat("old context ", 1000)},
				{Role: "assistant", Content: "a"}, {Role: "user", Content: "b"},
				{Role: "assistant", Content: "c"}, {Role: "user", Content: "d"},
			}
			cfg.ExtraTools = []ExtraBuiltinTool{lookupTool(func(context.Context, map[string]any) (string, error) {
				return "ok", nil
			})}
			var before, estimate int
			cfg.OnContextEstimate = func(n int) { estimate = n }
			read := cfg.DrainInbox
			cfg.DrainInbox = func(left int) (string, bool, error) {
				if pending.Load() && (estimate <= 0 || estimate >= before) {
					return "", false, errors.New("inbox saw stale pre-compaction estimate")
				}
				return read(left)
			}
			p := &scriptedProvider{steps: []scriptStep{
				func(context.Context, *provider.ChatRequest, func(provider.StreamDelta)) (*provider.ChatResponse, error) {
					if kind == "overflow" {
						return nil, provider.NewAPIError("openai", 400, "Your input exceeds the context window of this model.")
					}
					return &provider.ChatResponse{Usage: provider.Usage{InputTokens: 2000000}, ToolCalls: []provider.ToolCall{{ID: "one", Name: "lookup", Arguments: "{}"}}}, nil
				},
				func(context.Context, *provider.ChatRequest, func(provider.StreamDelta)) (*provider.ChatResponse, error) {
					before = estimate
					add()
					return &provider.ChatResponse{Content: "retained summary"}, nil
				},
				reply(provider.ChatResponse{Content: "updated"}),
			}}
			cfg.Provider = p
			got, err := runLoop(t, cfg)
			if err != nil || got.Content != "updated" || len(p.requests) != 3 {
				t.Fatalf("result=%+v err=%v calls=%d", got, err, len(p.requests))
			}
			msgs := p.requests[2].Messages
			if !strings.Contains(msgs[0].Content, "retained summary") || msgs[len(msgs)-1].Content != steeringText {
				t.Fatal("missing summary or latest user input")
			}
		})
	}
}

func TestSteerDuringCompactionPrecedesSampling(t *testing.T) {
	cfg, add, _ := steeringConfig(t)
	cfg.Model = "claude-opus-4-5"
	cfg.Prompt = ""
	cfg.Messages = longTranscript(3, func(int) []provider.ReasoningItem { return anthropicThinking("why") })
	for i := range cfg.Messages {
		if cfg.Messages[i].Role == "tool" {
			cfg.Messages[i].Content = strings.Repeat("row ", 55000)
		}
	}
	p := &scriptedProvider{steps: []scriptStep{
		func(ctx context.Context, req *provider.ChatRequest, _ func(provider.StreamDelta)) (*provider.ChatResponse, error) {
			if !strings.Contains(req.Messages[len(req.Messages)-1].Content, "handoff summary") {
				return nil, errors.New("missing compaction")
			}
			add()
			return &provider.ChatResponse{Content: "durable summary", Usage: provider.Usage{InputTokens: 150000, OutputTokens: 12}}, ctx.Err()
		},
		reply(provider.ChatResponse{Content: "updated", Usage: provider.Usage{InputTokens: 100}}),
	}}
	cfg.Provider = p
	got, err := runLoop(t, cfg)
	if err != nil || got.Content != "updated" {
		t.Fatalf("err=%v", err)
	}
	assertSteeredRequest(t, p)
	if !strings.Contains(p.requests[1].Messages[0].Content, "durable summary") {
		t.Fatal("compaction lost")
	}
	assertUsageInvariant(t, got, cfg.Model, 2, 150100, 12)
}

func TestSteerKeepsRunningToolAndSkipsStaleBatch(t *testing.T) {
	cfg, add, _ := steeringConfig(t)
	var calls int
	cfg.ExtraTools = []ExtraBuiltinTool{lookupTool(func(ctx context.Context, _ map[string]any) (string, error) {
		calls++
		if calls == 1 {
			add()
		}
		return "result", ctx.Err()
	})}
	p := &scriptedProvider{steps: []scriptStep{
		reply(provider.ChatResponse{ToolCalls: []provider.ToolCall{{ID: "first", Name: "lookup", Arguments: "{}"}, {ID: "tail", Name: "lookup", Arguments: "{}"}}}),
		toolCallReply("fresh", "lookup", "{}"),
		reply(provider.ChatResponse{Content: "updated"}),
	}}
	cfg.Provider = p
	got, err := runLoop(t, cfg)
	if err != nil || got.Content != "updated" || calls != 2 || len(p.requests) != 3 {
		t.Fatalf("result=%+v calls=%d err=%v", got, calls, err)
	}
	msgs := p.requests[1].Messages
	if len(msgs) < 3 || msgs[len(msgs)-1].Content != steeringText {
		t.Fatal("steer was not consumed after tool completion")
	}
	done, skipped := msgs[len(msgs)-3], msgs[len(msgs)-2]
	if done.ToolCallID != "first" || done.ToolFailed || skipped.ToolCallID != "tail" || skipped.ToolOutcome == nil || skipped.ToolOutcome.Code != "batch_skipped" || skipped.ToolOutcome.Certainty != "not_executed" {
		t.Fatalf("done=%+v skipped=%+v", done, skipped)
	}
}

func TestSteerToolWaitIsScopedToOneCall(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	wake := make(chan struct{}, 1)
	var checks atomic.Int32
	checked := make(chan struct{}, 2)
	steer := modelSteering{wake: wake, pending: func() bool {
		n := checks.Add(1)
		checked <- struct{}{}
		return n > 1 // a withdrawn message followed by a live one
	}}
	old, finish := steer.toolContext(ctx)
	if finish() || ToolWaitSignal(old) != nil {
		t.Fatal("an executor that outlived its call could start a watcher")
	}
	tool, finish := steer.toolContext(ctx)
	signal := ToolWaitSignal(tool)
	if signal == nil || ToolWaitSignal(tool) != signal {
		t.Fatal("multiple waits in one call must share the same signal")
	}
	wake <- struct{}{}
	select {
	case <-checked:
	case <-ctx.Done():
		t.Fatal("stale hint was not checked")
	}
	select {
	case <-signal:
		t.Fatal("withdrawn input interrupted the wait")
	default:
	}
	wake <- struct{}{}
	select {
	case <-signal:
	case <-ctx.Done():
		t.Fatal("verified steering did not wake the waiter")
	}
	if !finish() || tool.Err() != nil || checks.Load() != 2 {
		t.Fatal("the wait must yield the batch and keep the action context intact")
	}
}

func TestSteerToolWaitHonorsRefusalBeforeWake(t *testing.T) {
	cfg, _, pending := steeringConfig(t)
	calls := 0
	cfg.ExtraTools = []ExtraBuiltinTool{lookupTool(func(ctx context.Context, _ map[string]any) (string, error) {
		calls++
		pending.Store(true) // the input committed, but its publisher has not signalled yet
		return "", tooloutcome.New(tooloutcome.Permanent, "batch_skipped", "not_executed", "New input.", "replan_after_input").Err()
	})}
	p := &scriptedProvider{steps: []scriptStep{
		reply(provider.ChatResponse{ToolCalls: []provider.ToolCall{{ID: "first", Name: "lookup", Arguments: "{}"}, {ID: "tail", Name: "lookup", Arguments: "{}"}}}),
		reply(provider.ChatResponse{Content: "updated"}),
	}}
	cfg.Provider = p
	got, err := runLoop(t, cfg)
	if err != nil || calls != 1 || got.Content != "updated" {
		t.Fatalf("result=%+v calls=%d err=%v", got, calls, err)
	}
	assertSteeredRequest(t, p)
}

func TestSteerIgnoresWithdrawnSignalAndHonorsStop(t *testing.T) {
	for _, stop := range []bool{false, true} {
		cfg, add, pending := steeringConfig(t)
		ctx, cancel := context.WithCancel(cfg.Ctx)
		cfg.Ctx = ctx
		p := &scriptedProvider{steps: []scriptStep{func(callCtx context.Context, _ *provider.ChatRequest, _ func(provider.StreamDelta)) (*provider.ChatResponse, error) {
			if stop {
				cancel()
				add()
				return nil, callCtx.Err()
			}
			add()
			return &provider.ChatResponse{Content: "original"}, nil
		}}}
		if !stop {
			cfg.SteerPending = func() bool { pending.Store(false); return false }
		}
		cfg.Provider = p
		got, err := runLoop(t, cfg)
		cancel()
		if err != nil || len(p.requests) != 1 || (!stop && got.Content != "original") || (stop && !pending.Load()) {
			t.Fatalf("stop=%v got=%+v err=%v calls=%d", stop, got, err, len(p.requests))
		}
	}
}
