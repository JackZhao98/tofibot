package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestLocalAssistantPrompt(t *testing.T) {
	for _, raw := range []string{`{}`, `{"prompt":""}`, `{"prompt":"x","args":["--flag"]}`, `{"prompt":"x","prompt":"y"}`, `{"prompt":"a\u0000"}`, `{"prompt":"` + strings.Repeat("字", 1400) + `"}`} {
		if validateComputerArgs("assistant.codex", []byte(raw)) == nil {
			t.Fatal("accepted invalid prompt")
		}
	}
}

func TestLocalAssistantRequiresBoundHumanApproval(t *testing.T) {
	s := computerTestServer(t)
	m := enrollMac(t, s, "Helper", "assistant.codex", "assistant.claude")
	r := activeComputerRun(t, s)
	s.autoReviewProvider = allowReviewer{}
	if !strings.Contains(s.environmentsRunContext(r), "assistant.codex") {
		t.Fatal("missing detected CLI")
	}
	if _, err := s.store.queueComputerJob(Run{BotID: r.BotID}, m.id, "assistant.codex", []byte(`{"prompt":"hello"}`)); err == nil {
		t.Fatal("queued outside a run")
	}
	tool := computerActionTool(s, r)
	prompt := `{"prompt":"Check a synthetic calculation."}`
	for _, approve := range []bool{false, true} {
		done := make(chan error, 1)
		go func() {
			out, err := runCall(tool, m.id, "assistant.codex", prompt)
			if err == nil && !strings.Contains(out, "answer") {
				t.Error("answer missing")
			}
			done <- err
		}()
		var q Question
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			rows, err := s.store.PendingQuestions(r.ConversationID)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) == 1 {
				q = rows[0]
				break
			}
			time.Sleep(time.Millisecond * 10)
		}
		if q.Approval == nil || !strings.Contains(q.Approval.Payload, "synthetic calculation") || !strings.Contains(q.Approval.Payload, m.id) || m.poll(0) != nil {
			t.Fatal("missing exact approval or premature dispatch")
		}
		if _, duplicate, err := s.store.AnswerQuestion(q.ID, "user", approve); err != nil || duplicate {
			t.Fatalf("answer failed: duplicate=%v err=%v", duplicate, err)
		}
		if !approve {
			if err := <-done; toolCode(err) != "approval_denied" || m.poll(0) != nil {
				t.Fatalf("refusal: %v", err)
			}
			if _, err := runCall(tool, m.id, "assistant.codex", prompt); toolCode(err) != "approval_denied" {
				t.Fatalf("repeated after refusal: %v", err)
			}
			prompt = `{"prompt":"Check another synthetic calculation."}`
			continue
		}
		j := m.poll(2)
		if j == nil || j.Action != "assistant.codex" || j.BotID != r.BotID || j.RunID != r.ID {
			t.Fatal("missing bound job")
		}
		if _, ok := s.claimApproval(r, q.Approval.Target); ok {
			t.Fatal("assistant card reused for click")
		}
		if _, ok := s.claimBoundApproval(r, q.Approval.Target, q.Approval.Payload); ok {
			t.Fatal("approval reused")
		}
		m.answer(j, `{"text":"answer"}`)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tool.Execute(ctx, json.RawMessage("{}")); err == nil {
		t.Fatal("cancelled request")
	}
}
