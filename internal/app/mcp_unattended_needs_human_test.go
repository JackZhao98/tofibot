package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/JackZhao98/tofibot/internal/provider"
	"github.com/JackZhao98/tofibot/internal/runtime"
	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

func unattendedReviewFixture(t *testing.T, mode, decision string) *autoReviewFixture {
	t.Helper()
	f := newAutoReviewFixture(t)
	setSyntheticMCPEffect(t, f)
	if err := f.s.store.putAutoReviewMode(mode); err != nil {
		t.Fatal(err)
	}
	f.p.reply = func(_ context.Context, req *provider.ChatRequest) (*provider.ChatResponse, error) {
		return reviewReply(req, decision), nil
	}
	return f
}

func scheduleReviewer(f *scheduledMCPFixture, decision, risk string, confirmation bool) {
	f.p.reply = func(_ context.Context, req *provider.ChatRequest) (*provider.ChatResponse, error) {
		return v5ReviewReply(req, decision, risk, confirmation), nil
	}
}

func requireNeedsHumanUnattended(t *testing.T, f *scheduledMCPFixture, err error) {
	t.Helper()
	out, ok := tooloutcome.FromError(err)
	if !ok || out.Status != tooloutcome.Denied || out.Code != "mcp_needs_human_unattended" || out.Certainty != "not_executed" ||
		!strings.Contains(out.Message, "Synthetic semantic risk assessment.") || !strings.Contains(out.Message, "needs the owner's go-ahead in chat") || !strings.Contains(out.Message, "do not retry or route around it") ||
		out.Server != f.call.Server || out.Tool != f.call.Tool || !strings.Contains(out.Message, "Always allow") || !strings.HasPrefix(out.Link, "/settings/connections/") {
		t.Fatalf("outcome = %v", err)
	}
	questions, _ := f.s.store.ListQuestions(f.c.ID)
	for _, q := range questions {
		if q.Status == questionPending {
			t.Fatalf("pending card left for nobody: %+v", q)
		}
	}
	if f.effects.Load() != 0 || f.claimCount() != 0 {
		t.Fatalf("call executed: %d", f.effects.Load())
	}
}

// The tool returns a not_executed denial (a tool result, not a run failure),
// so the Bot keeps working and writes the summary that tells the owner.
func TestUnattendedNeedsHumanAndContextGapAreNotExecuted(t *testing.T) {
	for _, tc := range []struct {
		decision, risk string
		confirmation   bool
	}{{"needs_human", "high", true}, {"context_gap", "unknown", false}} {
		for _, delegated := range []bool{false, true} {
			t.Run(tc.decision+map[bool]string{false: "", true: "/delegated child"}[delegated], func(t *testing.T) {
				f := newScheduledMCPFixture(t, false, scheduleSourceChat)
				f.proposeTool("publish_note", false)
				scheduleReviewer(f, tc.decision, tc.risk, tc.confirmation)
				if delegated {
					f.delegate(f.colleague, false)
				}
				err := f.s.approveMCPCall(context.Background(), f.c, f.r, f.call)
				requireNeedsHumanUnattended(t, f, err)
				// The identical call stays refused with the same named code, without a new review.
				calls := f.p.calls.Load()
				requireNeedsHumanUnattended(t, f, f.s.approveMCPCall(context.Background(), f.c, f.r, f.call))
				if f.p.calls.Load() != calls {
					t.Fatal("repeat spent another review")
				}
			})
		}
	}
}

func TestUnattendedReviewerDenyStaysDeny(t *testing.T) {
	f := newScheduledMCPFixture(t, false, scheduleSourceChat)
	f.proposeTool("publish_note", false)
	scheduleReviewer(f, "deny", "high", false)
	out, ok := tooloutcome.FromError(f.s.approveMCPCall(context.Background(), f.c, f.r, f.call))
	if !ok || out.Code != "mcp_review_policy_denied" || f.claimCount() != 0 {
		t.Fatalf("deny = %+v", out)
	}
}

func TestUnattendedReviewerUnavailableNotExecuted(t *testing.T) {
	f := newScheduledMCPFixture(t, false, scheduleSourceChat)
	f.proposeTool("publish_note", false)
	f.p.reply = func(context.Context, *provider.ChatRequest) (*provider.ChatResponse, error) {
		return nil, context.DeadlineExceeded
	}
	out, ok := tooloutcome.FromError(f.s.approveMCPCall(context.Background(), f.c, f.r, f.call))
	if !ok || out.Certainty != "not_executed" || out.Code != "mcp_review_unavailable" || f.claimCount() != 0 {
		t.Fatalf("unavailable = %+v", out)
	}
}

// An owner-triggered run keeps the card.
func TestInteractiveNeedsHumanStillCreatesCard(t *testing.T) {
	f := unattendedReviewFixture(t, "auto", "needs_human")
	done := make(chan error, 1)
	go func() { done <- f.execute(context.Background()) }()
	q := waitReviewQuestion(t, f, "human_required")
	if q.Status != questionPending {
		t.Fatalf("interactive card = %+v", q)
	}
	if _, _, err := f.s.store.AnswerQuestion(q.ID, "synthetic-human", true); err != nil {
		t.Fatal(err)
	}
	if err := waitReviewDone(t, done); err != nil || f.effects.Load() != 1 {
		t.Fatalf("approved interactive card: %v effects=%d", err, f.effects.Load())
	}
}

// A schedule run whose reviewer allows still executes.
func TestUnattendedAllowStillExecutes(t *testing.T) {
	f := newScheduledMCPFixture(t, false, scheduleSourceChat)
	f.proposeTool("publish_note", false)
	scheduleReviewer(f, "allow", "medium", false)
	if err := f.s.approveMCPCall(context.Background(), f.c, f.r, f.call); err != nil || f.claimCount() != 1 {
		t.Fatalf("scheduled allow: %v claims=%d", err, f.claimCount())
	}
}

// A schedule run whose reviewer asks a person about a light call (reversible,
// private, no money) runs it: the saved schedule is the owner's request. An
// outward call in the same run stays with the owner.
func TestUnattendedLightNeedsHumanExecutes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outward bool
		runs    bool
	}{{"light", false, true}, {"outward", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newScheduledMCPFixture(t, false, scheduleSourceChat)
			f.proposeTool("publish_note", false)
			f.p.reply = func(_ context.Context, req *provider.ChatRequest) (*provider.ChatResponse, error) {
				var in struct {
					Digest string `json:"context_digest"`
				}
				_ = json.Unmarshal([]byte(req.Messages[0].Content), &in)
				cons := map[string]any{"summary": "s", "recipient": "", "amount": "", "affects": "a", "reversible": true, "outward": tc.outward, "scope": "one", "destructive": false, "access": false}
				raw, _ := json.Marshal(map[string]any{"decision": "needs_human", "reason": "Synthetic semantic risk assessment.", "context_digest": in.Digest, "risk_level": "medium", "confirmation_required": true, "consequence": cons})
				return &provider.ChatResponse{Content: string(raw)}, nil
			}
			err := f.s.approveMCPCall(context.Background(), f.c, f.r, f.call)
			if tc.runs {
				if err != nil || f.claimCount() != 1 {
					t.Fatalf("light scheduled call: %v claims=%d", err, f.claimCount())
				}
				return
			}
			requireNeedsHumanUnattended(t, f, err)
		})
	}
}

// The owner's Retry of a failed scheduled run is the same occurrence again:
// the schedule still authorizes it. A schedule paused since then does not.
func TestScheduleRetryKeepsOccurrenceAuthorization(t *testing.T) {
	for _, paused := range []bool{false, true} {
		t.Run(map[bool]string{false: "active", true: "paused"}[paused], func(t *testing.T) {
			f := newScheduledMCPFixture(t, false, scheduleSourceChat)
			f.setStatus(f.root.ID, "failed", "synthetic upstream parse error")
			retry, err := f.s.store.RetryRun(f.root.ID)
			if err != nil {
				t.Fatal(err)
			}
			f.target(retry)
			if paused {
				f.exec(`UPDATE schedules SET status='paused' WHERE id=?`, f.schedule.ID)
			}
			f.proposeTool("publish_note", false)
			scheduleReviewer(f, "allow", "medium", false)
			err = f.s.approveMCPCall(context.Background(), f.c, f.r, f.call)
			if paused {
				if err == nil || f.claimCount() != 0 {
					t.Fatalf("paused schedule retry executed: %v", err)
				}
				return
			}
			if err != nil || f.claimCount() != 1 {
				t.Fatalf("schedule retry: %v claims=%d", err, f.claimCount())
			}
		})
	}
}

// A Retry does not erase what the failed run did: a write whose outcome is
// unknown there still blocks an effect in the retry, as it would in one run.
func TestScheduleRetryKeepsUncertainEffectFence(t *testing.T) {
	f := newScheduledMCPFixture(t, false, scheduleSourceChat)
	f.uncertainMCPWrite("publish_note") // recorded on the original occurrence run
	f.setStatus(f.root.ID, "failed", "synthetic lost response")
	retry, err := f.s.store.RetryRun(f.root.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.target(retry)
	f.proposeTool("publish_note", false)
	scheduleReviewer(f, "allow", "medium", false)
	err = f.s.approveMCPCall(context.Background(), f.c, f.r, f.call)
	out, ok := tooloutcome.FromError(err)
	if !ok || out.Code != "mcp_review_context_missing" || f.claimCount() != 0 {
		t.Fatalf("retry after an unknown write executed: %v claims=%d", err, f.claimCount())
	}
}

// A run that failed on a tool's own error reply before rc.18 recorded it as
// mcp_result_unknown with the server's words; its Retry is not fenced.
func TestScheduleRetryAfterLegacyToolErrorReply(t *testing.T) {
	f := newScheduledMCPFixture(t, false, scheduleSourceChat)
	outcome := tooloutcome.New(tooloutcome.Uncertain, "mcp_result_unknown", "unknown", "Synthetic legacy tool error.", "verify_effect")
	outcome.RemoteError = "Synthetic validation error from the tool."
	call := `{"name":"mcp_schedule-fixture__publish_note","arguments":{"target":"alpha"}}`
	for _, event := range []runtime.ToolEvent{{CallID: "legacy", Name: "call_mcp_tool", Arguments: call, Status: "queued"}, {CallID: "legacy", Name: "call_mcp_tool", Status: "running"}, {CallID: "legacy", Name: "call_mcp_tool", Status: "failed", Result: outcome.JSON(), Outcome: &outcome}} {
		if err := f.s.store.RecordToolEvent(f.c.ID, f.r.BotID, f.r.ID, event); err != nil {
			t.Fatal(err)
		}
	}
	f.setStatus(f.root.ID, "failed", "synthetic tool error")
	retry, err := f.s.store.RetryRun(f.root.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.target(retry)
	f.proposeTool("publish_note", false)
	scheduleReviewer(f, "allow", "medium", false)
	if err := f.s.approveMCPCall(context.Background(), f.c, f.r, f.call); err != nil || f.claimCount() != 1 {
		t.Fatalf("retry after a legacy tool error: %v claims=%d", err, f.claimCount())
	}
}
