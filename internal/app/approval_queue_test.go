package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func seedApproval(t *testing.T, s *Store, c Conversation, action string) Question {
	t.Helper()
	run, err := s.AddRun(c.ID, c.BotID, "")
	if err != nil {
		t.Fatal(err)
	}
	in, err := normalizeQuestionInput(askQuestionInput{Question: "Allow " + action + "?", Type: questionApproval, Approval: &ApprovalDetails{Action: action, Target: "vm", Impact: "none"}})
	if err != nil {
		t.Fatal(err)
	}
	q, err := s.CreateQuestion(c.ID, run, in)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestApprovalQueueListsPendingAndRecap(t *testing.T) {
	s, c, _ := questionFixture(t)
	defer s.Close()
	a := seedApproval(t, s, c, "restart")
	b := seedApproval(t, s, c, "deploy")
	expired := seedApproval(t, s, c, "wipe")
	if _, err := s.db.Exec(`UPDATE questions SET status=?,updated_at=? WHERE id=?`, questionExpired, now(), expired.ID); err != nil {
		t.Fatal(err)
	}
	since := stampTime(time.Now().Add(-time.Hour))
	queue, err := s.ListApprovalQueue(since)
	if err != nil {
		t.Fatal(err)
	}
	if len(queue.Pending) != 2 || queue.Pending[0].QuestionID != a.ID || queue.Pending[1].QuestionID != b.ID {
		t.Fatalf("pending = %+v", queue.Pending)
	}
	if len(queue.Recap.Expired) != 1 || queue.Recap.Expired[0].QuestionID != expired.ID {
		t.Fatalf("recap = %+v", queue.Recap)
	}
}

func TestApprovalBatchDecidesAndIsolatesStale(t *testing.T) {
	s, c, _ := questionFixture(t)
	defer s.Close()
	server := &Server{store: s}
	a := seedApproval(t, s, c, "restart")
	b := seedApproval(t, s, c, "deploy")
	body := `{"decisions":[{"question_id":"` + a.ID + `","value":true},{"question_id":"missing","value":true},{"question_id":"` + b.ID + `","value":false}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/approvals/batch", strings.NewReader(body))
	rec := httptest.NewRecorder()
	if !server.routeApprovalQueue(rec, req, "approvals/batch") {
		t.Fatal("route not handled")
	}
	if rec.Code != 200 {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Results []approvalBatchResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Results) != 3 || !out.Results[0].OK || out.Results[1].OK || !out.Results[2].OK {
		t.Fatalf("results = %+v", out.Results)
	}
	queue, err := s.ListApprovalQueue(stampTime(time.Now().Add(-time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	if len(queue.Pending) != 0 || queue.Recap.Approved != 1 || queue.Recap.Denied != 1 {
		t.Fatalf("queue after batch = %+v", queue)
	}
}
