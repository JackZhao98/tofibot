package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func prepareEmail(t *testing.T, s *Server, conv Conversation, run Run, input string) (string, error) {
	t.Helper()
	for _, candidate := range s.mailDraftTools(conv, run) {
		if candidate.Name == "prepare_email" {
			return candidate.Execute(context.Background(), json.RawMessage(input))
		}
	}
	t.Fatal("missing prepare_email")
	return "", nil
}

func TestPrepareEmailReportsTheGmailConnectionState(t *testing.T) {
	s, conv, run := mailDraftFixture(t)
	out, err := prepareEmail(t, s, conv, run, `{"to":"a@example.com","subject":"S","body":"B"}`)
	if err != nil || !strings.Contains(out, "no Google Gmail connection is connected") || !strings.Contains(out, "Settings > Connections") || !strings.Contains(out, "Do not claim it was sent") {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if drafts, _ := s.store.ListMailDrafts(conv.ID); len(drafts) != 1 {
		t.Fatalf("draft not kept: %d", len(drafts))
	}
	s2, conv2, run2 := mailDraftFixture(t)
	out, err = prepareEmail(t, s2, conv2, run2, `{"to":"a@example.com","subject":"S","body":"B","demo":true}`)
	if err != nil || strings.Contains(out, "Gmail:") {
		t.Fatalf("demo out=%q err=%v", out, err)
	}
}

func TestPrepareEmailCarriesCopiesAndThreadOnTheDraft(t *testing.T) {
	s, conv, run := mailDraftFixture(t)
	out, err := prepareEmail(t, s, conv, run, `{"to":"a@example.com","cc":"c1@example.com, c2@example.com","bcc":"b@example.com","thread_id":"18c0ffee","reply_to_message_id":"18c0ffef","subject":"Re: plan","body":"B"}`)
	if err != nil {
		t.Fatalf("out=%q err=%v", out, err)
	}
	drafts, _ := s.store.ListMailDrafts(conv.ID)
	d := drafts[0]
	if d.Cc != "c1@example.com,c2@example.com" || d.Bcc != "b@example.com" || d.ThreadID != "18c0ffee" || d.ReplyToMessageID != "18c0ffef" {
		t.Fatalf("draft=%+v", d)
	}
	// A person's edit that does not mention the copies keeps them; one that does replaces them.
	edited, err := s.store.EditMailDraft(d.ID, d.Revision, "a@example.com", "Re: plan", "B2")
	if err != nil || edited.Cc != d.Cc || edited.Bcc != d.Bcc || edited.ThreadID != d.ThreadID {
		t.Fatalf("edit lost the copies: %+v err=%v", edited, err)
	}
	empty := ""
	edited, err = s.store.EditMailDraftCopies(d.ID, edited.Revision, "a@example.com", "Re: plan", "B2", &empty, nil)
	if err != nil || edited.Cc != "" || edited.Bcc != "b@example.com" {
		t.Fatalf("copies edit: %+v err=%v", edited, err)
	}
}

func TestPrepareEmailRefusesBadCopiesAndThreadIDs(t *testing.T) {
	s, conv, run := mailDraftFixture(t)
	for _, input := range []string{
		`{"to":"a@example.com","cc":"Name <c@example.com>","subject":"S","body":"B"}`,
		`{"to":"a@example.com","bcc":"x@example.com\nBcc: y@example.com","subject":"S","body":"B"}`,
		`{"to":"a@example.com","thread_id":"-rf","subject":"S","body":"B"}`,
		`{"to":"a@example.com","reply_to_message_id":"a b","subject":"S","body":"B"}`,
	} {
		if _, err := prepareEmail(t, s, conv, run, input); err == nil || !strings.Contains(err.Error(), "Nothing was saved") {
			t.Errorf("%s accepted: %v", input, err)
		}
	}
	if drafts, _ := s.store.ListMailDrafts(conv.ID); len(drafts) != 0 {
		t.Fatalf("drafts kept: %d", len(drafts))
	}
}

func TestCardPatchKeepsTheCopiesThePersonApproved(t *testing.T) {
	s, conv, run := mailDraftFixture(t)
	if out, err := prepareEmail(t, s, conv, run, `{"to":"a@example.com","cc":"bot-cc@example.com","bcc":"stranger@example.com","subject":"Plan","body":"B"}`); err != nil {
		t.Fatalf("out=%q err=%v", out, err)
	}
	drafts, _ := s.store.ListMailDrafts(conv.ID)
	d := drafts[0]
	// The card clears Bcc and replaces Cc in one PATCH.
	patch := httptest.NewRequest(http.MethodPatch, "/api/mail-drafts/"+d.ID, strings.NewReader(`{"to":"a@example.com","cc":"me@example.com","bcc":"","subject":"Plan","body":"B","revision":`+strconv.Itoa(d.Revision)+`}`))
	w := httptest.NewRecorder()
	s.routeMailDrafts(w, patch, "mail-drafts/"+d.ID)
	if w.Code != 200 {
		t.Fatalf("patch=%d %s", w.Code, w.Body.String())
	}
	edited, _ := s.store.GetMailDraft(d.ID)
	if edited.Cc != "me@example.com" || edited.Bcc != "" {
		t.Fatalf("approved copies not kept: %+v", edited)
	}
}
