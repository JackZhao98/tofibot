package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/JackZhao98/tofibot/internal/provider"
)

func TestToolsOnlyHooksCannotChangeDispatchAndPanicsAreIsolated(t *testing.T) {
	p := &scriptedProvider{steps: []scriptStep{
		reply(provider.ChatResponse{ToolCalls: []provider.ToolCall{
			{ID: "blocked", Name: "lookup", Arguments: `{"nest":{"key":"block"}}`},
			{ID: "allowed", Name: "lookup", Arguments: `{"nest":{"key":"original"}}`},
		}}),
		reply(provider.ChatResponse{Content: "done"}),
	}}
	var dispatched []string
	r, err := runLoop(t, AgentConfig{
		Provider: p, Prompt: "task",
		Hooks: &Hooks{
			PreToolCall: func(_ string, args map[string]any) (map[string]any, error) {
				nested := args["nest"].(map[string]any)
				if nested["key"] == "block" {
					panic("private policy failure")
				}
				nested["key"] = "mutated"
				return args, nil
			},
			PostToolCall: func(string, map[string]any, string) (string, error) { panic("observer failed") },
			PostAPICall:  func(int, int64, int64, bool) { panic("observer failed") },
		},
		ExtraTools: []ExtraBuiltinTool{lookupTool(func(_ context.Context, args map[string]any) (string, error) {
			dispatched = append(dispatched, args["nest"].(map[string]any)["key"].(string))
			return "recorded", nil
		})},
	})
	if err != nil || r.Content != "done" || len(dispatched) != 1 || dispatched[0] != "original" {
		t.Fatalf("result=%+v err=%v dispatched=%v", r, err, dispatched)
	}
	msgs := p.requests[1].Messages
	blocked, allowed := msgs[len(msgs)-2], msgs[len(msgs)-1]
	if blocked.ToolOutcome == nil || blocked.ToolOutcome.Code != "tool_hook_blocked" || strings.Contains(blocked.Content, "private") || allowed.Content != "recorded" {
		t.Fatalf("blocked=%+v allowed=%+v", blocked, allowed)
	}
}

func TestInvalidCompactionKeepsHistoryAndBillsAttempt(t *testing.T) {
	for _, bad := range []provider.ChatResponse{
		{Content: "   "},
		{Content: "partial", ToolCalls: []provider.ToolCall{{ID: "bogus", Name: "lookup", Arguments: "{}"}}},
	} {
		cfg, add, _ := steeringConfig(t)
		cfg.Prompt = ""
		cfg.Messages = []provider.Message{{Role: "user", Content: "original"}, {Role: "assistant", Content: "prior"}, {Role: "user", Content: "follow up"}}
		cfg.ExtraTools = []ExtraBuiltinTool{lookupTool(func(context.Context, map[string]any) (string, error) { return "found", nil })}
		cfg.OnCompact = func(int, int) { t.Fatal("invalid response replaced history") }
		bad.Usage = provider.Usage{InputTokens: 150, OutputTokens: 8}
		p := &scriptedProvider{steps: []scriptStep{
			reply(provider.ChatResponse{Usage: provider.Usage{InputTokens: 2000000}, ToolCalls: []provider.ToolCall{{ID: "first", Name: "lookup", Arguments: "{}"}}}),
			func(context.Context, *provider.ChatRequest, func(provider.StreamDelta)) (*provider.ChatResponse, error) {
				add()
				return &bad, nil
			},
			reply(provider.ChatResponse{Content: "done"}),
		}}
		cfg.Provider = p
		r, err := runLoop(t, cfg)
		if err != nil || r.Content != "done" || len(p.requests) != 3 {
			t.Fatalf("result=%+v err=%v calls=%d", r, err, len(p.requests))
		}
		msgs := p.requests[2].Messages
		if msgs[0].Content != "original" || msgs[len(msgs)-1].Content != steeringText {
			t.Fatalf("lost history or correction: %+v", msgs)
		}
		assertUsageInvariant(t, r, "test-model", 3, 2000150, 8)
	}
}

func TestSteeredRequestCarriesLimitsAcrossRestart(t *testing.T) {
	cfg, add, _ := steeringConfig(t)
	cfg.WebFetchMaxUses, cfg.WebFetchRunLimit = 2, 2
	var checkpoint *Continuation
	stopped := errors.New("simulated restart")
	cfg.OnCheckpoint = func(_ string, c *Continuation) error {
		checkpoint = c
		return stopped
	}
	cfg.Provider = &scriptedProvider{steps: []scriptStep{
		func(context.Context, *provider.ChatRequest, func(provider.StreamDelta)) (*provider.ChatResponse, error) {
			add()
			return &provider.ChatResponse{Content: "obsolete", ReasoningReplayRejected: true, WebFetchRequests: 2}, nil
		},
	}}
	if _, err := runLoop(t, cfg); !errors.Is(err, stopped) || checkpoint == nil {
		t.Fatalf("checkpoint=%+v err=%v", checkpoint, err)
	}
	cfg.Continuation, cfg.OnCheckpoint = checkpoint, nil
	p := &scriptedProvider{steps: []scriptStep{reply(provider.ChatResponse{Content: "updated"})}}
	cfg.Provider = p
	r, err := runLoop(t, cfg)
	if err != nil || r.Content != "updated" || len(p.requests) != 1 {
		t.Fatalf("result=%+v err=%v calls=%d", r, err, len(p.requests))
	}
	req := p.requests[0]
	if req.WebFetch != nil || !req.OmitReasoningReplay {
		t.Fatalf("resumed with stale settings: replay=%t fetch=%+v", !req.OmitReasoningReplay, req.WebFetch)
	}
	seen := 0
	for _, m := range req.Messages {
		if strings.Contains(m.Content, steeringText) {
			seen++
		}
		if strings.Contains(m.Content, "obsolete") {
			t.Fatal("replayed obsolete response")
		}
	}
	if seen != 1 {
		t.Fatalf("correction appeared %d times", seen)
	}
}
