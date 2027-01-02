package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func commitmentTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.db.Exec(`INSERT INTO bots(id,name,instructions,model,dm_conversation_id,created_at) VALUES('b1','Bot','be kind','m','c1',?)`, now()); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCommitmentLedgerLifecycle(t *testing.T) {
	s := commitmentTestStore(t)
	later, err := s.addCommitment("b1", "c1", "Ask for the NAS path", "needed to archive the film", "2027-01-02T09:00:00.000000000Z")
	if err != nil {
		t.Fatal(err)
	}
	sooner, err := s.addCommitment("b1", "c1", "Check the download", "", "2027-01-01T20:25:00.000000000Z")
	if err != nil {
		t.Fatal(err)
	}
	open, err := s.listCommitments("b1", false, 50)
	if err != nil || len(open) != 2 || open[0].ID != sooner.ID || open[1].ID != later.ID {
		t.Fatalf("open order = %+v, %v", open, err)
	}
	newTitle := "Ask for the NAS path and folder"
	updated, err := s.updateCommitment("b1", later.ID, &newTitle, nil, nil)
	if err != nil || updated.Title != newTitle {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	closed, err := s.closeCommitment("b1", sooner.ID, commitmentDone)
	if err != nil || closed.Status != commitmentDone || closed.ClosedAt == "" {
		t.Fatalf("close = %+v, %v", closed, err)
	}
	if _, err := s.closeCommitment("b1", sooner.ID, commitmentDone); err == nil {
		t.Fatal("closing twice should fail")
	}
	if _, err := s.updateCommitment("other-bot", later.ID, &newTitle, nil, nil); err == nil {
		t.Fatal("another Bot must not update the commitment")
	}
	open, _ = s.listCommitments("b1", false, 50)
	if len(open) != 1 {
		t.Fatalf("open after close = %d", len(open))
	}
	all, _ := s.listCommitments("b1", true, 50)
	if len(all) != 2 || all[0].Status != commitmentOpen {
		t.Fatalf("all = %+v", all)
	}
}

func TestCommitmentsContextRecap(t *testing.T) {
	s := commitmentTestStore(t)
	if got := s.commitmentsContext("b1"); got != "" {
		t.Fatalf("empty ledger context = %q", got)
	}
	if _, err := s.addCommitment("b1", "c1", "Frontier install", "gate must be unlocked first", "2027-01-06T08:00:00.000000000Z"); err != nil {
		t.Fatal(err)
	}
	got := s.commitmentsContext("b1")
	for _, want := range []string{"[open commitments]", "Frontier install", "gate must be unlocked", "2027-01-06", "commitment_update"} {
		if !strings.Contains(got, want) {
			t.Fatalf("context missing %q:\n%s", want, got)
		}
	}
}

func TestCommitmentToolAndRoute(t *testing.T) {
	s := commitmentTestStore(t)
	srv := &Server{store: s}
	tool := srv.commitmentTool(Conversation{ID: "c1", Kind: "dm"}, Run{BotID: "b1"})
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"action":"add","title":"Check the download","next_followup_at":"2027-01-01T20:25:00-08:00"}`))
	if err != nil || !strings.Contains(out, "Check the download") {
		t.Fatalf("add = %s, %v", out, err)
	}
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"action":"add","title":"x","next_followup_at":"tomorrow"}`)); err == nil {
		t.Fatal("bad follow-up time should fail")
	}
	out, err = tool.Execute(context.Background(), json.RawMessage(`{"action":"list"}`))
	if err != nil || !strings.Contains(out, "2027-01-02T04:25:00") {
		t.Fatalf("list = %s, %v", out, err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/commitments?bot_id=b1", nil)
	rec := httptest.NewRecorder()
	if !srv.routeCommitments(rec, req, "commitments") || rec.Code != http.StatusOK {
		t.Fatalf("route = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Check the download") {
		t.Fatalf("route body = %s", rec.Body.String())
	}
}
