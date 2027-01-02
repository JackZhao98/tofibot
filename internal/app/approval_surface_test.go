package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The approval card names the surface from the server's record: guardAction
// remembers where a refused action would run against the label the model must
// echo in request_approval's target, and the card carries it whatever the
// model writes. A label guarded on two surfaces shows both.
func TestApprovalCardCarriesServerSurface(t *testing.T) {
	s, mac, run, _ := personalGuardServer(t, "confirm")
	tool := computerActionTool(s, run)
	_, err := runCall(tool, mac.id, "desktop.type", `{"text":"hello","effect":"send"}`)
	if toolCode(err) != "user_confirmation_required" || !strings.Contains(err.Error(), "real desktop of Studio Mac") {
		t.Fatalf("Mac desktop refusal: %v", err)
	}
	// The same label guarded on the Bot computer in the same run: the card
	// must not guess which surface the person is approving.
	if _, err := s.guardAction(context.Background(), run, actionReview{Kind: "type", Effect: "send", Text: "hello", Surface: surfaceBotComputer}); toolCode(err) != "user_confirmation_required" || !strings.Contains(err.Error(), "on the Bot computer") {
		t.Fatalf("Bot computer refusal: %v", err)
	}
	want := []ApprovalSurface{{Kind: surfaceMacDesktop, Computer: "Studio Mac"}, {Kind: surfaceBotComputer}}
	if got := s.approvalSurfacesForTarget(run, "hello"); len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("recorded surfaces: %+v", got)
	}

	conv, err := s.store.GetConversation(run.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.approvalTool(conv, run).Execute(context.Background(), json.RawMessage(
			`{"question":"Send it?","action":"Type hello","target":"hello","impact":"Sends the message"}`))
		done <- err
	}()
	var card Question
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		pending, err := s.store.PendingQuestions(run.ConversationID)
		if err == nil && len(pending) == 1 {
			card = pending[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if card.Approval == nil || len(card.Approval.Surfaces) != len(want) || card.Approval.Surfaces[0] != want[0] || card.Approval.Surfaces[1] != want[1] {
		t.Fatalf("card surfaces: %+v", card.Approval)
	}
	if _, _, err := s.store.AnswerQuestion(card.ID, "human", true); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// The model cannot put a surface on a card itself.
	if _, err := normalizeQuestionInput(askQuestionInput{Question: "Send it?", Type: questionApproval, Approval: &ApprovalDetails{
		Action: "Type hello", Target: "hello", Impact: "Sends the message",
		Surfaces: []ApprovalSurface{{Kind: surfaceBotComputer}},
	}}); err == nil {
		t.Fatal("model-supplied surface accepted")
	}
}

// Omitting computer_id follows the run's environment order, so the tool
// descriptions say so instead of implying the Bot computer: a Mac first
// means that Mac's real desktop / built-in browser.
func TestComputerToolDescriptionsNameTheDefaultSurface(t *testing.T) {
	s, _, _, run, _ := computerDesktopServer(t, "confirm")
	enrollMac(t, s, "Browser Mac", "browser.open")
	desktop := desktopTool(t, s, run)
	for _, want := range []string{"Without computer_id", "Mac first means that Mac's real desktop, not the Bot computer"} {
		if !strings.Contains(desktop.Description, want) {
			t.Errorf("computer_desktop description lacks %q: %s", want, desktop.Description)
		}
	}
	browser, ok := toolNamed(s.microVMTools(run), "computer_browser")
	if !ok {
		t.Fatal("no computer_browser")
	}
	for _, want := range []string{"Without computer_id", "Mac first: that Mac's built-in browser", "not the person's everyday Safari or Chrome"} {
		if !strings.Contains(browser.Description, want) {
			t.Errorf("computer_browser description lacks %q: %s", want, browser.Description)
		}
	}
}
