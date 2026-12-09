package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// newFixtureRun starts another attended chat run in the fixture conversation
// (or in conv when given) and points the fixture at it.
func newFixtureRun(t *testing.T, f *autoReviewFixture, conv string) Run {
	t.Helper()
	if conv == "" {
		conv = f.c.ID
	}
	if _, err := f.s.store.db.Exec(`UPDATE runs SET status='done' WHERE id=?`, f.r.ID); err != nil {
		t.Fatal(err)
	}
	// The client id is an idempotency key: a fresh one per run.
	_, r, _, err := f.s.store.AddUserRun(conv, f.r.BotID, "Read the synthetic public fact for alpha.", "synthetic-native-ingress-"+uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.store.db.Exec(`UPDATE runs SET status='running' WHERE id=?`, r.ID); err != nil {
		t.Fatal(err)
	}
	r.Status = "running"
	f.r = r
	return r
}

// answerRoute answers a card through the owner question route (the only
// path that may create a grant) and returns the decoded response.
func answerRoute(t *testing.T, f *autoReviewFixture, id string, body string) (int, map[string]json.RawMessage) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/questions/"+id+"/answer", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	if !f.s.routeQuestions(rec, req, "questions/"+id+"/answer") {
		t.Fatal("question route not matched")
	}
	var out map[string]json.RawMessage
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func pendingCard(t *testing.T, f *autoReviewFixture) Question {
	t.Helper()
	// Wait for the call to reach the gate (signalled by the fixture), then for
	// its card. Both are bounded by the test's deadline, not a fixed budget.
	deadline := time.NewTimer(testBudget(t))
	defer deadline.Stop()
	select {
	case <-f.gateEntered:
	case <-deadline.C:
		t.Fatal("the call never reached the approval gate")
	}
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	for {
		qs, err := f.s.store.ListQuestions(f.c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(qs) > 0 && qs[0].RunID == f.r.ID && qs[0].Status == questionPending {
			return qs[0]
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatal("no pending card for the current run")
		}
	}
}

func cardForRun(t *testing.T, f *autoReviewFixture, run string) Question {
	t.Helper()
	qs, err := f.s.store.ListQuestions(f.c.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range qs {
		if q.RunID == run {
			return q
		}
	}
	t.Fatalf("no card for run %s", run)
	return Question{}
}

// "Approve and remember in this chat" is retired: no card offers it, and an old
// client asking for it is refused without answering the card.
func TestRememberRetiredAnswerIsRefused(t *testing.T) {
	f := newAutoReviewFixture(t)
	done := make(chan error, 1)
	go func() { done <- f.execute(context.Background()) }()
	q := pendingCard(t, f)
	var raw string
	if err := f.s.store.db.QueryRow(`SELECT approval_json FROM questions WHERE id=?`, q.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, `"remember"`) {
		t.Fatalf("the card still offers remember: %s", raw)
	}
	if code, out := answerRoute(t, f, q.ID, `{"value":true,"remember":true}`); code != 400 || !strings.Contains(string(out["error"])+string(out["code"]), "remember_not_available") {
		t.Fatalf("remember answer: %d %s", code, out)
	}
	if current, _ := f.s.store.GetQuestion(q.ID); current.Status != questionPending {
		t.Fatalf("a refused remember answered the card: %+v", current)
	}
	if code, _ := answerRoute(t, f, q.ID, `{"value":false}`); code != 200 {
		t.Fatalf("deny: %d", code)
	}
	if err := waitReviewDone(t, done); err == nil {
		t.Fatal("a denied call executed")
	}
}

// A card a grant answered before the upgrade never executes: the claim gives
// it back to a person.
func TestRememberedAnswerBeforeUpgradeWithdrawsAtClaim(t *testing.T) {
	f := newAutoReviewFixture(t)
	r := newFixtureRun(t, f, "")
	in, _ := normalizeQuestionInput(askQuestionInput{Question: "Allow this external tool call?", Type: questionApproval, Approval: &ApprovalDetails{Action: "Call " + f.call.Tool, Target: "MCP server " + f.call.Server, Impact: "x", Payload: string(f.call.Arguments)}, ExpiresInSeconds: 600})
	q, err := f.s.store.CreateQuestion(f.c.ID, r, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.store.db.Exec(`INSERT INTO mcp_call_approvals(question_id,run_id,action_hash,server,tool,config_fingerprint,tier_binding,remember_eligible) VALUES(?,?,?,?,?,?,?,1)`, q.ID, r.ID, mcpApprovalHash(f.call), f.call.Server, f.call.Tool, f.call.ConfigVersion, f.call.TierBinding); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.store.db.Exec(`UPDATE questions SET status=?,answer_json='true',answered_by=? WHERE id=?`, questionAnswered, rememberedApprovalActor, q.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.claimMCPApproval(context.Background(), f.c, r, f.call, q.ID); !errors.Is(err, errAutoReviewInvalidated) {
		t.Fatalf("claim on a retired memory = %v", err)
	}
	current, _ := f.s.store.GetQuestion(q.ID)
	var claimed string
	_ = f.s.store.db.QueryRow(`SELECT claimed_at FROM mcp_call_approvals WHERE question_id=?`, q.ID).Scan(&claimed)
	if current.Status != questionPending || current.AnsweredBy != "" || len(current.Answer) != 0 || claimed != "" {
		t.Fatalf("withdrawn card: %+v claimed=%q", current, claimed)
	}
}

// Startup retires every live grant so the table matches what decides.
func TestRememberedGrantsRetiredAtMigration(t *testing.T) {
	f := newAutoReviewFixture(t)
	if _, err := f.s.store.db.Exec(`INSERT INTO mcp_remembered_approvals(id,account_id,conversation_id,bot_id,source_question_id,source_run_id,server,tool,config_fingerprint,tier_binding,target_key,target_kind,created_at,created_by,expires_at) VALUES(?,?,?,?,'q','r','s','t','f','b','k','exact',?,?,?)`, uuid.NewString(), "acct", f.c.ID, f.r.BotID, now(), "human", time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if err := migrateRememberedApprovals(f.s.store.db); err != nil {
		t.Fatal(err)
	}
	var live int
	if err := f.s.store.db.QueryRow(`SELECT COUNT(*) FROM mcp_remembered_approvals WHERE revoked_at=''`).Scan(&live); err != nil || live != 0 {
		t.Fatalf("live grants after migration: %d %v", live, err)
	}
}
