package app

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/JackZhao98/tofibot/internal/runtime"
	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

func isLocalAssistant(action string) bool {
	return action == "assistant.codex" || action == "assistant.claude"
}

// Only the prompt crosses the device boundary. Never accept flags, a
// working directory, environment variables, shell syntax as options or
// credentials for the local program.
func assistantPrompt(raw []byte) (string, bool) {
	var prompt string
	if !utf8.Valid(raw) || !decodeReviewFields(raw, map[string]any{"prompt": &prompt}) || strings.TrimSpace(prompt) == "" || len(prompt) > 4096 || strings.IndexByte(prompt, 0) >= 0 {
		return "", false
	}
	return prompt, true
}

const assistantApprovalAction = "Send a question to a local CLI"

func assistantApprovalOutcome(approved bool) tooloutcome.Outcome {
	if !approved {
		return tooloutcome.New(tooloutcome.Denied, "approval_denied", "not_executed", "The person declined sending this prompt to the local CLI. Do not retry.", "explain_blocker")
	}
	return tooloutcome.New("approval_recorded", "approval_recorded", "not_executed", "The person approved this exact prompt. Repeat computer_action with identical arguments to send it to the local CLI.", "repeat_exact_call")
}

// Require a human decision for each exact prompt, even when AutoReview would
// allow it. The companion separately asks the person at the local terminal.
func (s *Server) guardLocalAssistant(ctx context.Context, r Run, device, action string, raw []byte) (func(error), error) {
	prompt, ok := assistantPrompt(raw)
	if !ok || !isLocalAssistant(action) {
		return nil, tooloutcome.InvalidArguments("Pass only prompt, a nonempty string up to 4096 bytes.")
	}
	row, err := s.store.computerRow(device)
	if err != nil || !grantedAction(row.Capabilities, action) {
		return nil, capabilityNotGrantedOutcome(action).Err()
	}
	c, err := s.store.GetConversation(r.ConversationID)
	if err != nil {
		return nil, err
	}
	if err := requireHumanPresent(c); err != nil {
		return nil, err
	}
	if s.store.steerPending(r.ID) {
		return nil, runtime.ToolWaitYielded()
	}
	payload, _ := json.Marshal(map[string]string{"computer_id": device, "action": action, "prompt": prompt})
	target := action + " · " + device
	questions, err := s.store.ListQuestions(r.ConversationID)
	if err != nil {
		return nil, err
	}
	for _, q := range questions {
		if q.RunID == r.ID && q.Approval != nil && q.Approval.Payload == string(payload) && q.Status == questionAnswered && string(q.Answer) == "false" {
			return nil, assistantApprovalOutcome(false).Err()
		}
	}
	claim := func() (func(error), bool) {
		if id, ok := s.claimBoundApproval(r, target, string(payload)); ok {
			return func(e error) { s.settleApprovalClaim(id, e) }, true
		}
		return nil, false
	}
	if settle, ok := claim(); ok {
		return settle, nil
	}
	if err := s.yieldComputerOwner(r); err != nil {
		return nil, err
	}
	q, err := s.CreateQuestion(c.ID, r, askQuestionInput{Type: questionApproval, Question: "Send this prompt to " + action + " on " + oneLine(row.Name, 60) + "?", Approval: &ApprovalDetails{
		Action: assistantApprovalAction, Target: target, Payload: string(payload),
		Surfaces: []ApprovalSurface{{Kind: surfaceMacDesktop, Computer: oneLine(row.Name, 60)}},
		Impact:   "The local CLI will send the prompt to its model provider using your account. Usage charges may apply. No file or shell access is requested.",
	}})
	if err != nil {
		return nil, err
	}
	if _, err = s.store.Event(c.ID, "question", q.Card()); err != nil {
		return nil, err
	}
	answer, err := s.WaitQuestion(ctx, q.ID)
	if err != nil {
		return nil, err
	}
	if string(answer) != "true" {
		return nil, assistantApprovalOutcome(false).Err()
	}
	if settle, ok := claim(); ok {
		return settle, nil
	}
	return nil, runtime.ToolWaitYielded()
}
