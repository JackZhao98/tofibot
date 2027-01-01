package app

// Host approval cards for guarded consequential actions (browser clicks,
// typing, uploads, and input/writes/commands on a person's own computer).
//
// Before this, guardAction told the model to ask with request_approval and
// matched the human's answer by element label alone: the card wording was
// model-written and an approval for one "Place order" could clear a
// different one in the same run. Now the host builds the card itself from
// what it observed, binds it to the exact action payload, and waits on it
// in the guarded call, the same shape as the MCP gate and the local-CLI
// gate. One card covers exactly one action: claiming is single-use
// (click_approval_claims), and a changed kind, effect, element, text, page
// or app is a different payload that needs its own card.
//
// Timeout and denial degrade instead of killing the run: the action is
// skipped (it never dispatched, so certainty is not_executed), the agent
// continues the remaining work and reports the skip. See
// ApprovalDetails.DegradeOnExpiry.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

// hostActionPayload is the exact binding a card approves. It is shown on
// the card as the full-arguments detail, so the person sees the same bytes
// the claim later compares.
type hostActionPayload struct {
	Kind    string `json:"kind"`
	Effect  string `json:"effect"`
	Element string `json:"element,omitempty"`
	Text    string `json:"text,omitempty"`
	// Oversize typed text is bound by hash with a preview, never truncated
	// into a binding that a different text could also match.
	TextSHA256 string `json:"text_sha256,omitempty"`
	URL        string `json:"page_url,omitempty"`
	Title      string `json:"page_title,omitempty"`
	App        string `json:"application,omitempty"`
	Window     string `json:"window_title,omitempty"`
}

func hostActionBinding(a actionReview) string {
	p := hostActionPayload{
		Kind: a.Kind, Effect: a.Effect, Element: a.Element,
		URL: a.URL, Title: a.Title, App: a.App, Window: a.Window,
	}
	if utf8.RuneCountInString(a.Text) > actionReviewMaxRunes {
		sum := sha256.Sum256([]byte(a.Text))
		p.TextSHA256 = hex.EncodeToString(sum[:])
		p.Text = trimRunes(a.Text, 500)
	} else {
		p.Text = a.Text
	}
	encoded, _ := json.Marshal(p)
	return string(encoded)
}

// hostActionApprovalOutcome resolves a host action card after a human
// answer, in the resume result and in the guarded call alike.
func hostActionApprovalOutcome(approved bool) tooloutcome.Outcome {
	if !approved {
		return tooloutcome.New(tooloutcome.Denied, "approval_denied", "not_executed",
			"The person did not approve this action. It was not executed. Do not repeat it or perform the same effect another way in this run. Continue the remaining work and tell the user this step was skipped.",
			"explain_blocker")
	}
	return tooloutcome.New("approval_recorded", "approval_recorded", "not_executed",
		"The person approved this exact action; it has not executed yet. Repeat the identical action now, with no changed details.",
		"repeat_exact_call")
}

// askHostActionApproval shows one host-built card for the guarded action
// and waits for the decision. Approval returns the settle func for the
// single-use claim; denial and expiry return a skip-and-continue outcome.
func (s *Server) askHostActionApproval(ctx context.Context, r Run, a actionReview, label, reason string) (func(error), error) {
	payload := hostActionBinding(a)
	target := approvalLabelText(label)
	if target == "" {
		target = a.Kind
	}
	claim := func() (func(error), bool) {
		if id, ok := s.claimBoundApproval(r, target, payload); ok {
			return func(e error) { s.settleApprovalClaim(id, e) }, true
		}
		return nil, false
	}
	if settle, ok := claim(); ok {
		return settle, nil
	}
	questions, err := s.store.ListQuestions(r.ConversationID)
	if err != nil {
		return nil, err
	}
	var pending *Question
	for i := range questions {
		q := &questions[i]
		if q.RunID != r.ID || q.Approval == nil || q.Approval.Payload != payload || !q.Approval.DegradeOnExpiry {
			continue
		}
		switch {
		case q.Status == questionAnswered && strings.TrimSpace(string(q.Answer)) == "false":
			// Already refused in this run: no second card for the same
			// exact action, and no route around the refusal.
			return nil, hostActionApprovalOutcome(false).Err()
		case q.Status == questionExpired:
			return nil, approvalExpiredDegradeOutcome().Err()
		case q.Status == questionPending:
			pending = q
		}
	}
	c, err := s.store.GetConversation(r.ConversationID)
	if err != nil {
		return nil, err
	}
	if err := requireHumanPresent(c); err != nil {
		return nil, err
	}
	q := pending
	if q == nil {
		where := a.URL
		if where == "" {
			where = a.App
		}
		impact := "Approving covers only this exact action, once. If nobody answers before the card expires, the action is skipped and the rest of the work continues."
		if where != "" {
			impact = "Where: " + trimRunes(where, 300) + ". " + impact
		}
		if reason = strings.TrimSpace(reason); reason != "" {
			impact = "Why you are being asked: " + trimRunes(reason, 500) + " " + impact
		}
		in, normalizeErr := normalizeQuestionInput(askQuestionInput{
			Question: "Allow this " + a.Kind + "?",
			Type:     questionApproval,
			Approval: &ApprovalDetails{
				Action:  trimRunes(fmt.Sprintf("%s (%s)", a.Kind, a.Effect), 1000),
				Target:  target,
				Impact:  impact,
				Payload: payload,
			},
		})
		if normalizeErr != nil {
			return nil, normalizeErr
		}
		in.Approval.DegradeOnExpiry = true
		created, createErr := s.CreateQuestion(c.ID, r, in)
		if createErr != nil {
			return nil, createErr
		}
		if _, err := s.store.Event(c.ID, "question", created.Card()); err != nil {
			return nil, err
		}
		q = &created
	}
	answer, err := s.WaitQuestion(ctx, q.ID)
	if err != nil {
		// Includes the suspension signal: the run parks on this card and
		// resumes with hostActionApprovalOutcome or the expiry outcome.
		return nil, err
	}
	if strings.TrimSpace(string(answer)) != "true" {
		if strings.Contains(string(answer), questionExpired) {
			return nil, approvalExpiredDegradeOutcome().Err()
		}
		return nil, hostActionApprovalOutcome(false).Err()
	}
	if settle, ok := claim(); ok {
		return settle, nil
	}
	// Approved but the claim was spent or fenced by a newer user message:
	// never dispatch on a stale approval.
	return nil, tooloutcome.New(tooloutcome.Denied, "approval_claim_failed", "not_executed",
		"This approval can no longer clear the action, so it was not executed. Continue the remaining work and tell the user this step was skipped.",
		"explain_blocker").Err()
}
