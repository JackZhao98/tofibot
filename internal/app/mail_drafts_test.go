package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func mailDraftFixture(t *testing.T) (*Server, Conversation, Run) {
	t.Helper()
	s, err := NewServer(Config{DataDir: t.TempDir(), Engine: testEngine{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	bot, err := s.store.CreateBot("秘书", "", "model")
	if err != nil {
		t.Fatal(err)
	}
	conv, err := s.store.GetConversation(bot.DMConversationID)
	if err != nil {
		t.Fatal(err)
	}
	_, run, _, err := s.store.AddUserRun(conv.ID, bot.ID, "准备邮件", "mail-draft-test")
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := s.store.SetRunStatus(run.ID, "running", ""); err != nil || !changed {
		t.Fatalf("running: %v %v", changed, err)
	}
	return s, conv, run
}

func TestMailDraftCardNeverSendsRealMail(t *testing.T) {
	s, conv, run := mailDraftFixture(t)
	var tool Tool
	for _, candidate := range s.mailDraftTools(conv, run) {
		if candidate.Name == "prepare_email" {
			tool = candidate
		}
	}
	if tool.Name == "" {
		t.Fatal("missing prepare_email")
	}
	input := []byte(`{"to":"recipient@example.com","subject":"进度","body":"这是草稿"}`)
	if _, err := tool.Execute(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	drafts, err := s.store.ListMailDrafts(conv.ID)
	if err != nil || len(drafts) != 1 || drafts[0].Status != "pending" {
		t.Fatalf("drafts=%+v err=%v", drafts, err)
	}
	d := drafts[0]
	if _, err := s.store.EditMailDraft(d.ID, 1, "recipient@example.com", "进度更新", "用户修改的正文"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.EditMailDraft(d.ID, 1, d.To, d.Subject, d.Body); err == nil {
		t.Fatal("stale edit accepted")
	}
	// The card cannot send: Gmail's MCP send tool needs form elicitation, so the
	// approved draft is created in Gmail and sent there. It stays pending here.
	for _, revision := range []int{1, 2} {
		r := httptest.NewRequest(http.MethodPost, "/api/mail-drafts/"+d.ID+"/send", strings.NewReader(`{"revision":`+string([]byte{byte('0' + revision)})+`}`))
		w := httptest.NewRecorder()
		s.routeMailDrafts(w, r, "mail-drafts/"+d.ID+"/send")
		if w.Code != 409 {
			t.Fatalf("send revision %d=%d %s", revision, w.Code, w.Body.String())
		}
	}
	got, err := s.store.GetMailDraft(d.ID)
	if err != nil || got.Status != "pending" || got.Body != "用户修改的正文" {
		t.Fatalf("status=%+v %v", got, err)
	}
}

func TestMockMailDraftCanCompleteWithoutGoogleAndNeverSends(t *testing.T) {
	s, conv, run := mailDraftFixture(t)
	var tool Tool
	for _, candidate := range s.mailDraftTools(conv, run) {
		if candidate.Name == "prepare_email" {
			tool = candidate
		}
	}
	if _, err := tool.Execute(context.Background(), []byte(`{"to":"person@example.com","subject":"UI 演示","body":"演示正文","demo":true}`)); err != nil {
		t.Fatal(err)
	}
	drafts, err := s.store.ListMailDrafts(conv.ID)
	if err != nil || len(drafts) != 1 || !drafts[0].Demo {
		t.Fatalf("mock drafts=%+v %v", drafts, err)
	}
	t.Setenv("TOFI_MCP_RUNNER_URL", "")
	t.Setenv("TOFI_MCP_RUNNER_TOKEN_FILE", "")
	r := httptest.NewRequest(http.MethodPost, "/api/mail-drafts/"+drafts[0].ID+"/send", strings.NewReader(`{"revision":1}`))
	w := httptest.NewRecorder()
	s.routeMailDrafts(w, r, "mail-drafts/"+drafts[0].ID+"/send")
	if w.Code != 200 {
		t.Fatalf("mock complete=%d %s", w.Code, w.Body.String())
	}
	got, _ := s.store.GetMailDraft(drafts[0].ID)
	if got.Status != "sent" || !got.Demo {
		t.Fatalf("mock result=%+v", got)
	}
}

// A placeholder recipient reaches the model as an English repair hint, not as
// the localized UI text, and nothing is saved.
func TestPrepareEmailRejectsPlaceholderRecipientWithRepairHint(t *testing.T) {
	s, conv, run := mailDraftFixture(t)
	var tool Tool
	for _, candidate := range s.mailDraftTools(conv, run) {
		if candidate.Name == "prepare_email" {
			tool = candidate
		}
	}
	_, err := tool.Execute(context.Background(), []byte(`{"to":"[landlord email]","subject":"Notice","body":"Hello"}`))
	if err == nil {
		t.Fatal("placeholder recipient accepted")
	}
	for _, want := range []string{"literal email addresses", "leave to empty", "Nothing was saved"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error lacks %q: %v", want, err)
		}
	}
	if drafts, _ := s.store.ListMailDrafts(conv.ID); len(drafts) != 0 {
		t.Fatalf("drafts=%+v", drafts)
	}
	// The HTTP path classifies by sentinel (stable code), never by wording.
	if _, _, verr := validateMailDraft("[x]", "s", "b"); !errors.Is(verr, errMailRecipientInval) {
		t.Fatalf("validate error = %v", verr)
	}
}
