package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func postExpectedRun(t *testing.T, s *Server, c Conversation, client, expected string) *httptest.ResponseRecorder {
	t.Helper()
	input := map[string]string{"client_message_id": client, "content": "Keep the current version."}
	if expected != "" {
		input["expected_run_id"] = expected
	}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.postMessage(w, httptest.NewRequest(http.MethodPost, "/api/conversations/"+c.ID+"/messages", bytes.NewReader(body)), c)
	return w
}

func TestSteerTargetRejectsLateInputBeforeChangingTheNextRun(t *testing.T) {
	s, c, old := steerFixture(t, false)
	for _, status := range []string{"running", "done"} {
		if ok, err := s.store.SetRunStatus(old.ID, status, ""); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	reject := func(client string) {
		t.Helper()
		w := postExpectedRun(t, s, c, client, old.ID)
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"steer_target_changed"`) {
			t.Fatalf("late input: %d %s", w.Code, w.Body.String())
		}
	}
	reject("no-target")
	next := queueRun(t, s.store, c.ID, old.BotID, "", "")
	if ok, err := s.store.SetRunStatus(next.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	wake, done := s.store.watchSteering(next.ID)
	defer done()
	reject("late")
	if msgs, _, err := s.store.Messages(c.ID, 0, 20); err != nil || len(msgs) != 1 || len(wake) != 0 || s.store.unreadSteerCount(next.ID) != 0 {
		t.Fatalf("conflict changed conversation or woke next run: %+v %v", msgs, err)
	}
	if runs, err := s.store.Runs(c.ID); err != nil || len(runs) != 2 {
		t.Fatalf("conflict started a new turn: %+v %v", runs, err)
	}
	// After review, a fresh submission can target the run that is visible now.
	if w := postExpectedRun(t, s, c, "reviewed", next.ID); w.Code != http.StatusAccepted || len(wake) != 1 || s.store.unreadSteerCount(next.ID) != 1 {
		t.Fatalf("fresh submission: %d %s", w.Code, w.Body.String())
	}
}

func TestSteerTargetDeduplicatesBeforeCheckingSuccessor(t *testing.T) {
	s, c, old := steerFixture(t, false)
	if ok, err := s.store.SetRunStatus(old.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	spec := []runSpec{{BotID: old.BotID, Model: old.Model, ExpectedRunID: old.ID}}
	m, _, queued, _, err := s.store.addUserRunsSteering(c.ID, "Keep the current version.", "original", spec, nil)
	if err != nil || len(queued) != 1 || queued[0].RunID != old.ID {
		t.Fatalf("expected delivery to the original run: %+v %v", queued, err)
	}
	next, created, err := s.store.closeRunForContinuation(old.ID)
	if err != nil || !created {
		t.Fatal(created, err)
	}
	w := postExpectedRun(t, s, c, "original", old.ID)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), m.ID) {
		t.Fatalf("lost acknowledgement: %d %s", w.Code, w.Body.String())
	}
	if _, _, _, _, err := s.store.addUserRunsSteering(c.ID, "Late input.", "late", spec, nil); !errors.Is(err, errSteerTargetChanged) {
		t.Fatalf("yielding run accepted a new submission: %v", err)
	}
	if got, err := s.store.GetRun(next.ID); err != nil || got.Status != "queued" || got.TriggerMessageID != m.ID || s.store.unreadSteerCount(next.ID) != 0 {
		t.Fatalf("conflict displaced the queued successor: %+v %v", got, err)
	}
}

func TestSteerTargetOptionalOnLegacyDMAndUnsupportedForGroup(t *testing.T) {
	s, c, old := steerFixture(t, false)
	if ok, err := s.store.SetRunStatus(old.ID, "running", ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if w := postExpectedRun(t, s, c, "legacy", ""); w.Code != http.StatusAccepted || s.store.unreadSteerCount(old.ID) != 1 {
		t.Fatalf("legacy client: %d %s", w.Code, w.Body.String())
	}
	group, chat, target := steerFixture(t, true)
	if w := postExpectedRun(t, group, chat, "group", target.ID); w.Code != http.StatusBadRequest {
		t.Fatalf("group silently ignored a DM target: %d %s", w.Code, w.Body.String())
	}
}
