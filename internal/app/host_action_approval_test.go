package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/JackZhao98/tofibot/internal/provider"
	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

// answerPendingCard waits for the host card a guarded action raised and
// answers it as the human, so a blocking guard call can resolve in tests.
func answerPendingCard(t *testing.T, s *Server, conv Conversation, approve bool) Question {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		pending, err := s.store.PendingQuestions(conv.ID)
		if err == nil && len(pending) > 0 {
			q := pending[len(pending)-1]
			if _, _, err := s.store.AnswerQuestion(q.ID, "human", approve); err != nil {
				t.Fatalf("answer card: %v", err)
			}
			return q
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no approval card appeared")
	return Question{}
}

// denyHostCards answers every host approval card in the conversation with
// a refusal, for tests whose subject is the gate refusing an action rather
// than the card itself. It writes the answer directly so it also works
// when the fixture run is not in a status AnswerQuestion accepts.
func denyHostCards(t *testing.T, s *Server, convID string) {
	t.Helper()
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		for {
			select {
			case <-done:
				return
			default:
			}
			pending, err := s.store.PendingQuestions(convID)
			if err == nil {
				for _, q := range pending {
					if q.Approval != nil && q.Approval.DegradeOnExpiry {
						_, _ = s.store.db.Exec(`UPDATE questions SET status='answered',answer_json='false',answered_by='human',updated_at=? WHERE id=? AND status='pending'`, now(), q.ID)
					}
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
}

// latestCardTarget is the target the newest approval card in the
// conversation shows the person.
func latestCardTarget(t *testing.T, s *Server, convID string) string {
	t.Helper()
	questions, err := s.store.ListQuestions(convID)
	if err != nil || len(questions) == 0 {
		t.Fatalf("cards: %v", err)
	}
	q := questions[0] // ListQuestions is newest first
	if q.Approval == nil {
		t.Fatalf("newest card has no approval details: %+v", q)
	}
	return q.Approval.Target
}

func confirmReviewer(t *testing.T, s *Server) {
	t.Helper()
	s.autoReviewProvider = &reviewStub{t: t, reply: func(context.Context, *provider.ChatRequest) (*provider.ChatResponse, error) {
		return &provider.ChatResponse{Content: `{"decision":"confirm","reason":"spending money"}`}, nil
	}}
}

func TestHostActionCardApproveClaimsOnce(t *testing.T) {
	s, bot, conv := contextSurfaceServer(t)
	_, run, _, err := s.store.AddUserRun(conv.ID, bot.ID, "buy the ticket", "host-card-approve")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.SetRunStatus(run.ID, "running", ""); err != nil {
		t.Fatal(err)
	}
	confirmReviewer(t, s)
	action := actionReview{Kind: "click", Effect: "purchase", Element: "Place order", URL: "https://shop.example/checkout"}
	type result struct {
		settle func(error)
		err    error
	}
	done := make(chan result, 1)
	go func() {
		settle, err := s.guardAction(context.Background(), run, action)
		done <- result{settle, err}
	}()
	q := answerPendingCard(t, s, conv, true)
	if q.Approval == nil || !q.Approval.DegradeOnExpiry || q.Approval.Target != "Place order" {
		t.Fatalf("host card = %+v", q.Approval)
	}
	if !strings.Contains(q.Approval.Payload, "shop.example") || !strings.Contains(q.Approval.Impact, "only this exact action") {
		t.Fatalf("card payload/impact = %q / %q", q.Approval.Payload, q.Approval.Impact)
	}
	res := <-done
	if res.err != nil || res.settle == nil {
		t.Fatalf("approved guard: err=%v", res.err)
	}
	// Anti-replay: the same approval cannot clear the action a second time,
	// and a changed page is a different action needing its own card. Both
	// would raise a fresh card, so answer those too and check the claim
	// still belongs to the new card, not the spent one.
	res.settle(nil)
	go func() {
		settle, err := s.guardAction(context.Background(), run, action)
		done <- result{settle, err}
	}()
	q2 := answerPendingCard(t, s, conv, false)
	if q2.ID == q.ID {
		t.Fatal("spent approval was reused instead of a fresh card")
	}
	if res := <-done; res.err == nil {
		t.Fatal("denied repeat must not dispatch")
	} else if o, ok := tooloutcome.FromError(res.err); !ok || o.Code != "approval_denied" || o.NextAction != "explain_blocker" {
		t.Fatalf("denied outcome = %v", res.err)
	}
	// The refusal fences the identical action for the rest of the run: no
	// third card.
	if _, err := s.guardAction(context.Background(), run, action); err == nil {
		t.Fatal("refused action must stay refused")
	} else if o, ok := tooloutcome.FromError(err); !ok || o.Code != "approval_denied" {
		t.Fatalf("refusal fence outcome = %v", err)
	}
	if pending, _ := s.store.PendingQuestions(conv.ID); len(pending) != 0 {
		t.Fatalf("refused action raised another card: %+v", pending)
	}
}

func TestHostActionCardBindingSeparatesSameLabel(t *testing.T) {
	a := actionReview{Kind: "click", Effect: "purchase", Element: "Place order", URL: "https://a.example/"}
	b := a
	b.URL = "https://b.example/"
	if hostActionBinding(a) == hostActionBinding(b) {
		t.Fatal("same label on a different page must bind differently")
	}
	long := actionReview{Kind: "type", Effect: "send", Text: strings.Repeat("x", actionReviewMaxRunes+1)}
	other := long
	other.Text = strings.Repeat("x", actionReviewMaxRunes) + "y"
	if hostActionBinding(long) == hostActionBinding(other) {
		t.Fatal("oversize text must bind by hash, not preview")
	}
}

func TestDegradableExpiryResumesRunInsteadOfFailingIt(t *testing.T) {
	s, bot, conv := contextSurfaceServer(t)
	_, run, _, err := s.store.AddUserRun(conv.ID, bot.ID, "buy the ticket", "host-card-expire")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.SetRunStatus(run.ID, "waiting", ""); err != nil {
		t.Fatal(err)
	}
	in, err := normalizeQuestionInput(askQuestionInput{
		Question: "Allow this click?", Type: questionApproval,
		Approval: &ApprovalDetails{Action: "click (purchase)", Target: "Place order", Impact: "Charges the card", Payload: `{"kind":"click"}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	in.Approval.DegradeOnExpiry = true
	in.ExpiresInSeconds = 1
	q, err := s.store.CreateQuestion(conv.ID, run, in)
	if err != nil {
		t.Fatal(err)
	}
	// Park the run on the card, then let the card expire.
	checkpoint := []byte(`{"version":1}`)
	if _, err := s.store.db.Exec(`INSERT INTO run_input_waits(run_id,question_id,checkpoint_json,state,created_at) VALUES(?,?,?,'waiting',?)`, run.ID, q.ID, string(checkpoint), now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.db.Exec(`UPDATE questions SET expires_at=? WHERE id=?`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano), q.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.store.refreshInputWaits(conv.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.store.GetQuestion(q.ID)
	if err != nil || got.Status != questionExpired {
		t.Fatalf("card after expiry = %+v, %v", got, err)
	}
	if s.store.hasApprovalExpiry(run.ID) {
		t.Fatal("degradable expiry must not enter approval-expiry recovery")
	}
	var status string
	if err := s.store.db.QueryRow(`SELECT status FROM runs WHERE id=?`, run.ID).Scan(&status); err != nil || status != "queued" {
		t.Fatalf("run status = %q, %v; want queued to continue", status, err)
	}
	outcome := s.inputResumeOutcome(got)
	if outcome == nil || outcome.Status != tooloutcome.Expired || outcome.NextAction != "explain_blocker" || outcome.Certainty != "not_executed" {
		t.Fatalf("resume outcome = %+v", outcome)
	}
	if !strings.Contains(s.inputResumeResult(got), "Continue the remaining work") {
		t.Fatalf("resume result = %s", s.inputResumeResult(got))
	}
}

func TestModelCannotSetDegradeOnExpiry(t *testing.T) {
	_, err := normalizeQuestionInput(askQuestionInput{
		Question: "Allow?", Type: questionApproval,
		Approval: &ApprovalDetails{Action: "x", Target: "y", Impact: "z", DegradeOnExpiry: true},
	})
	if err == nil {
		t.Fatal("model-supplied degrade_on_expiry must be rejected")
	}
}
