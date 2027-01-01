package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/JackZhao98/tofibot/internal/provider"
	"github.com/JackZhao98/tofibot/internal/runtime"
	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

func TestActionReviewSupersededBeforeDispatch(t *testing.T) {
	s, c, r := steerFixture(t, false)
	if ok, err := s.store.SetRunStatus(r.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	action := actionReview{Kind: "click", Effect: "send", Element: "Send"}
	// The limit falls outside the preview stored in the inbox.
	change := strings.Repeat("detail ", 320) + "Do not send yet."
	reviewer := &reviewStub{t: t}
	reviewer.reply = func(_ context.Context, req *provider.ChatRequest) (*provider.ChatResponse, error) {
		var a actionReview
		if err := json.Unmarshal([]byte(req.Messages[0].Content), &a); err != nil {
			t.Fatal(err)
		}
		switch len(a.Updates) {
		case 0:
			sendWhileWorking(t, s, c, r, change, "pause")
		case 1:
			if a.Updates[0].Text != change || a.Request != "Prepare the original result" {
				t.Fatal("reviewer lost the original or the end of a correction")
			}
			return &provider.ChatResponse{Content: `{"decision":"confirm","reason":"paused"}`}, nil
		case 2:
			if a.Updates[1].Text != "Send the approved draft now." {
				t.Fatal("missing later authorization")
			}
		}
		return &provider.ChatResponse{Content: `{"decision":"allow","reason":"covered"}`}, nil
	}
	s.autoReviewProvider = reviewer
	for range 2 {
		_, err := s.guardAction(t.Context(), r, action)
		if o, ok := tooloutcome.FromError(err); !ok || o.Code != "batch_skipped" || o.Certainty != "not_executed" {
			t.Fatalf("stale proposal: %v", err)
		}
	}
	if reviewer.calls.Load() != 1 {
		t.Fatal("unread correction triggered another review")
	}
	read := func() {
		if rows, err := s.store.drainInboxForRun(r, 1); err != nil || len(rows) != 1 {
			t.Fatal(rows, err)
		}
	}
	read()
	denyHostCards(t, s, c.ID)
	if _, err := s.guardAction(t.Context(), r, action); toolCode(err) != "approval_denied" {
		t.Fatalf("review missed pause: %v", err)
	}
	sendWhileWorking(t, s, c, r, "Send the approved draft now.", "resume")
	read()
	if _, err := s.guardAction(t.Context(), r, action); err != nil {
		t.Fatalf("clarification not considered: %v", err)
	}
}

func TestActionReviewOldApprovalCannotOutliveCorrection(t *testing.T) {
	s, c, r := steerFixture(t, false)
	if ok, err := s.store.SetRunStatus(r.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	q, err := s.store.CreateQuestion(c.ID, r, askQuestionInput{Question: "Send?", Type: "approval", Approval: &ApprovalDetails{Action: "Click", Target: "Send", Impact: "Sends draft"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.store.AnswerQuestion(q.ID, "user", true); err != nil {
		t.Fatal(err)
	}
	sendWhileWorking(t, s, c, r, "Wait until tomorrow.", "defer")
	if rows, err := s.store.drainInboxForRun(r, 1); err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if _, ok := s.claimApproval(r, "Send"); ok {
		t.Fatal("stale approval spent after correction")
	}
}

func TestActionReviewRejectsAmbiguousAllow(t *testing.T) {
	for _, text := range []string{`do not execute {"decision":"allow"}`, `{"decision":"confirm","decision":"allow"}`, `{"decision":"allow","confirmation_required":true}`, `{"decision":"allow"}{}`, `{"decision":"allow","reason":null}`} {
		if _, _, ok := parseActionVerdict(&provider.ChatResponse{Content: text}); ok {
			t.Fatalf("accepted %s", text)
		}
	}
	if _, _, ok := parseActionVerdict(&provider.ChatResponse{Content: `{"decision":"allow"}`, ToolCalls: []provider.ToolCall{{ID: "unexpected"}}}); ok {
		t.Fatal("accepted a tool call")
	}
	if d, _, ok := parseActionVerdict(&provider.ChatResponse{Content: "```json\n{\"decision\":\"allow\",\"reason\":\"covered\"}\n```"}); !ok || d != "allow" {
		t.Fatal("lost well formed fenced verdict")
	}
}

func TestMCPReviewSteerRequiresVerifiedDelivery(t *testing.T) {
	f := newProvenanceReviewFixture(t)
	text := strings.Repeat("detail ", 310) + "Use the second record instead."
	m, _, queued := sendWhileWorking(t, f.s, f.c, f.r, text, "steer")
	if len(queued) != 1 {
		t.Fatal("fixture did not queue input")
	}
	read := func() (mcpReviewContext, string) {
		x, digest, err := readMCPReviewContext(f.s.store.db, f.c, f.r)
		if err != nil {
			t.Fatal(err)
		}
		return x, digest
	}
	x, before := read()
	if len(x.ReadSteers) != 0 || len(x.LaterUserMessages) != 1 || len(mcpAuthorizationSources(x)) != 1 {
		t.Fatal("pending input gained authority")
	}
	if rows, err := f.s.store.drainInboxForRun(f.r, 1); err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	x, after := read()
	grants := mcpAuthorizationSources(x)
	if before == after || len(x.ReadSteers) != 1 || x.ReadSteers[0].Text != text || len(x.LaterUserMessages) != 0 || len(grants) != 2 || grants[1].MessageID != m.ID || grants[1].GrantScope != "read_user_update" {
		t.Fatalf("invalid delivery binding: grants=%+v", grants)
	}
	diagnosticExec(t, f, `UPDATE bot_inbox SET consumed_by_run='other' WHERE anchor=?`, m.ID)
	x, _ = read()
	if len(x.ReadSteers) != 0 || len(mcpAuthorizationSources(x)) != 1 {
		t.Fatal("another run's input granted authority")
	}
	diagnosticExec(t, f, `UPDATE bot_inbox SET consumed_by_run=? WHERE anchor=?`, f.r.ID, m.ID)
	diagnosticExec(t, f, `DELETE FROM user_message_ingress WHERE message_id=?`, m.ID)
	_, _, err := readMCPReviewContext(f.s.store.db, f.c, f.r)
	assertContextDiagnostic(t, err, mcpContextIntentProvenance)
}

func TestMCPReviewSteerInvalidatesUnclaimedApproval(t *testing.T) {
	f := newProvenanceReviewFixture(t)
	q := createReviewedUnclaimed(t, f)
	sendWhileWorking(t, f.s, f.c, f.r, "Pause before doing anything else.", "hold")
	if _, err := f.s.claimMCPApproval(t.Context(), f.c, f.r, f.call, q.ID); err == nil {
		t.Fatal("old automatic approval survived a new instruction")
	}
}

// A reviewer may take the entire review timeout. A correction must release
// the foreground tool before that, even if a cancelled reviewer returns allow.
func TestActionReviewSteerEndsOnlyReviewWait(t *testing.T) {
	s, c, r := steerFixture(t, false)
	if ok, err := s.store.SetRunStatus(r.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	wake, stop := s.store.watchSteering(r.ID)
	defer stop()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	reviewer := &reviewStub{t: t, reply: func(reviewCtx context.Context, _ *provider.ChatRequest) (*provider.ChatResponse, error) {
		sendWhileWorking(t, s, c, r, "Hold the submission.", "pause-review")
		<-reviewCtx.Done()
		return &provider.ChatResponse{Content: `{"decision":"allow","reason":"old request"}`}, nil
	}}
	s.autoReviewProvider = reviewer
	submitted, skipped, reads := 0, 0, 0
	call := reviewCall{"submit_form", "{}"}
	engine := reviewBatchEngine(t, [][]reviewCall{{call, call}}, 0)
	_, err := engine.Run(ctx, runtime.Request{
		RunID: r.ID, BotID: r.BotID, Messages: []runtime.Message{{Role: "user", Content: "Prepare the form."}},
		Tools: []Tool{{Name: call.name, Parameters: map[string]any{"type": "object"}, Execute: func(ctx context.Context, _ json.RawMessage) (string, error) {
			settle, err := s.guardAction(ctx, r, actionReview{Kind: "click", Effect: "submit", Element: "Submit"})
			if err != nil {
				return "", err
			}
			submitted++
			settle(nil)
			return "submitted", nil
		}}},
		Steer: wake, SteerPending: func() bool { return s.store.steerPending(r.ID) },
		DrainInbox: func(int) (string, bool, error) {
			rows, err := s.store.drainInboxForRun(r, 1)
			if err != nil || len(rows) == 0 {
				return "", false, err
			}
			reads++
			return rows[0].Body, true, nil
		},
		OnToolEvent: func(ev runtime.ToolEvent) error {
			if ev.Outcome != nil && ev.Outcome.Code == "batch_skipped" && ev.Outcome.Certainty == "not_executed" {
				skipped++
			}
			return nil
		},
	})
	if err != nil || ctx.Err() != nil || reviewer.calls.Load() != 1 || submitted != 0 || reads != 1 || skipped != 2 {
		t.Fatalf("err=%v ctx=%v reviews=%d dispatched=%d reads=%d skipped=%d", err, ctx.Err(), reviewer.calls.Load(), submitted, reads, skipped)
	}
}

func TestActionReviewKeepsCompletePayload(t *testing.T) {
	s, bot, conv := contextSurfaceServer(t)
	run := contextSurfaceRun(t, s, conv, bot, "Prepare the upload.")
	for _, tc := range []struct {
		kind string
		text string
	}{
		{"upload", strings.Repeat("part.pdf, ", 30) + "private.csv, " + strings.Repeat("part.pdf, ", 30)},
		{"type", strings.Repeat("a", 2048) + "中" + strings.Repeat("b", 2047)},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			reviewer := &reviewStub{t: t, reply: func(_ context.Context, req *provider.ChatRequest) (*provider.ChatResponse, error) {
				var got actionReview
				if err := json.Unmarshal([]byte(req.Messages[0].Content), &got); err != nil {
					t.Fatal(err)
				}
				if got.Text != tc.text {
					t.Fatal("reviewer did not receive complete original text")
				}
				return &provider.ChatResponse{Content: `{"decision":"allow","reason":"covered"}`}, nil
			}}
			s.autoReviewProvider = reviewer
			if _, err := s.guardAction(t.Context(), run, actionReview{Kind: tc.kind, Effect: "send", Text: tc.text}); err != nil {
				t.Fatal(err)
			}
		})
	}
	reviewer := &reviewStub{t: t, reply: func(context.Context, *provider.ChatRequest) (*provider.ChatResponse, error) {
		t.Fatal("reviewer called for over-limit text")
		return nil, nil
	}}
	s.autoReviewProvider = reviewer
	denyHostCards(t, s, conv.ID)
	if _, err := s.guardAction(t.Context(), run, actionReview{Kind: "type", Effect: "send", Text: strings.Repeat("x", 4097)}); toolCode(err) != "approval_denied" || reviewer.calls.Load() != 0 {
		t.Fatalf("over-limit payload: err=%v reviewer calls=%d", err, reviewer.calls.Load())
	}
}
