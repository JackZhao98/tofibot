package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/JackZhao98/tofibot/internal/runtime"
)

func TestCleanResultFactsAndFollowUpsDropInsteadOfRefusing(t *testing.T) {
	facts := cleanResultFacts([]ResultFact{{" Rows ", " 42 "}, {"", "x"}, {"Empty", " "}, {strings.Repeat("l", 41), "v"}, {"a", "1"}, {"b", "2"}, {"c", "3"}})
	if len(facts) != 3 || facts[0] != (ResultFact{"Rows", "42"}) || facts[2].Label != "b" {
		t.Fatalf("facts=%v", facts)
	}
	ups := cleanFollowUps([]string{" Go on ", "go on", "", strings.Repeat("x", 161), "Tighter", "Third", "Fourth"})
	if len(ups) != 3 || ups[0] != "Go on" || ups[1] != "Tighter" || ups[2] != "Third" {
		t.Fatalf("follow-ups=%v", ups)
	}
}

// The Bot's own facts and follow-ups travel with its answer to the published
// message, on the live event and on history reads; a run that proposes nothing
// has no result.
func TestAnswerCarriesTheRunResultToTheMessage(t *testing.T) {
	s := spendStore(t)
	bot, err := s.CreateBot("Result Bot", "", "model")
	if err != nil {
		t.Fatal(err)
	}
	_, runs, _, err := s.AddUserRuns(bot.DMConversationID, "go", "client-1", []runSpec{{BotID: bot.ID}})
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%v err=%v", runs, err)
	}
	if _, err = s.SetRunStatus(runs[0].ID, "running", ""); err != nil {
		t.Fatal(err)
	}
	extras := messageAnswerExtras{Outcome: "done", Facts: []ResultFact{{"Rows", "42"}}, FollowUps: []string{"Chart it"}}
	if err = s.recordMessageAnswerWith(runs[0].ID, "call-1", "the answer", extras); err != nil {
		t.Fatal(err)
	}
	m, finished, err := s.FinishRun(runs[0].ID, bot.DMConversationID, bot.ID, "the answer")
	if err != nil || !finished {
		t.Fatalf("finish=%v err=%v", finished, err)
	}
	if m.Result == nil || m.Result.Outcome != "done" || len(m.Result.Facts) != 1 || len(m.Result.FollowUps) != 1 {
		t.Fatalf("live message result=%+v", m.Result)
	}
	hist, _, err := s.Messages(bot.DMConversationID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	var got *RunResult
	for _, h := range hist {
		if h.ID == m.ID {
			got = h.Result
		}
	}
	if got == nil || got.FollowUps[0] != "Chart it" || got.Facts[0].Value != "42" {
		t.Fatalf("history result=%+v", got)
	}
}

func TestAnswerWithoutFactsOrFollowUpsHasNoResult(t *testing.T) {
	s := spendStore(t)
	bot, _ := s.CreateBot("Plain Bot", "", "model")
	_, runs, _, _ := s.AddUserRuns(bot.DMConversationID, "go", "client-1", []runSpec{{BotID: bot.ID}})
	_, _ = s.SetRunStatus(runs[0].ID, "running", "")
	if err := s.recordMessageAnswerWith(runs[0].ID, "call-1", "plain", messageAnswerExtras{Outcome: "done"}); err != nil {
		t.Fatal(err)
	}
	m, _, err := s.FinishRun(runs[0].ID, bot.DMConversationID, bot.ID, "plain")
	if err != nil || m.Result != nil {
		t.Fatalf("result=%+v err=%v", m.Result, err)
	}
}

func TestFailedRunRecordsOneNotificationNamedFailed(t *testing.T) {
	s := spendStore(t)
	bot, _ := s.CreateBot("Fail Bot", "", "model")
	_, runs, _, _ := s.AddUserRuns(bot.DMConversationID, "go", "client-1", []runSpec{{BotID: bot.ID}})
	_, _ = s.SetRunStatus(runs[0].ID, "running", "")
	if _, err := s.SetRunStatus(runs[0].ID, "failed", "boom"); err != nil {
		t.Fatal(err)
	}
	wantKinds(t, s, attentionRunFailed)
	rows := attentionRows(t, s)
	if len(rows) != 1 || rows[0].Seq == nil {
		t.Fatalf("a failed-run row points at the conversation's newest message: %+v", rows)
	}
	if got := deliveryOutcome(DeliveryItem{Kind: attentionRunFailed}); got != "failed" {
		t.Fatalf("outcome=%q", got)
	}
	// A cancelled run is the person's own act: nothing to tell.
}

func TestDeliveryOutcomeNamesLongRunsOnly(t *testing.T) {
	for _, tc := range []struct {
		it   DeliveryItem
		want string
	}{
		{DeliveryItem{Kind: attentionReply}, ""},
		{DeliveryItem{Kind: attentionReply, Detail: attentionLongRun}, "done"},
		{DeliveryItem{Kind: attentionTaskResult}, "done"},
		{DeliveryItem{Kind: attentionNeedsYou}, "needs_you"},
		{DeliveryItem{Kind: attentionSpendAlert}, ""},
	} {
		if got := deliveryOutcome(tc.it); got != tc.want {
			t.Errorf("%+v: got %q want %q", tc.it, got, tc.want)
		}
	}
}

// Only the answer that closes a run names an outcome; a note in the middle of a
// long run does not, and neither does a run that failed.
func TestOnlyTheFinalAnswerOfALongRunIsMarkedLong(t *testing.T) {
	s := spendStore(t)
	bot, _ := s.CreateBot("Long Bot", "", "model")
	_, runs, _, _ := s.AddUserRuns(bot.DMConversationID, "go", "client-1", []runSpec{{BotID: bot.ID}})
	_, _ = s.SetRunStatus(runs[0].ID, "running", "")
	old := stampTime(time.Now().Add(-10 * time.Minute))
	if _, err := s.db.Exec(`UPDATE runs SET created_at=? WHERE id=?`, old, runs[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.FinishRun(runs[0].ID, bot.DMConversationID, bot.ID, "the answer"); err != nil {
		t.Fatal(err)
	}
	rows := attentionRows(t, s)
	if len(rows) != 1 || rows[0].Detail != attentionLongRun {
		t.Fatalf("rows=%+v", rows)
	}
}

// A normal chat run answers through send_message; the facts and follow-ups the
// model sends there reach the published message.
func TestToolAnswerWithFactsAndFollowUpsReachesTheMessage(t *testing.T) {
	s, run := dmRun(t, dmFuncEngine(func(ctx context.Context, req runtime.Request) (runtime.Result, error) {
		_, err := callTool(ctx, req, "send_message", "call-1", map[string]any{
			"purpose": "answer", "outcome": "done", "text": "Done.",
			"facts":      []map[string]any{{"label": "High", "value": "62"}},
			"follow_ups": []string{"Show the week"},
		})
		return runtime.Result{}, err
	}))
	rows := assistantRows(t, s.store, run.ConversationID)
	if len(rows) != 1 || rows[0].Result == nil || len(rows[0].Result.Facts) != 1 || len(rows[0].Result.FollowUps) != 1 {
		t.Fatalf("rows=%+v result=%+v", rows, rows[0].Result)
	}
}

// The optional answer fields are named beside the request of a structured run,
// and their wording follows the prompt rules: principles only, no examples.
func TestResultFieldsAreNamedInTheRequestNoteWithoutExamples(t *testing.T) {
	srv, err := NewServer(Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	b, _ := srv.store.CreateBot("Prompt Bot", "", "model")
	c, _ := srv.store.GetConversation(b.DMConversationID)
	_, run, _, err := srv.store.AddUserRun(c.ID, b.ID, "hello", "line-1")
	if err != nil {
		t.Fatal(err)
	}
	run.structured = true
	pm, system := srv.buildContextParts(c, run, b)
	if strings.Contains(system, "follow_ups") {
		t.Fatal("the fields belong beside the request, not in the cached system text")
	}
	if note := pm[len(pm)-2].Content; !strings.Contains(note, "follow_ups") || !strings.Contains(note, "facts") {
		t.Fatalf("the request note must name the fields: %q", note)
	}
	for _, text := range []string{messageFactsDescription, messageFollowUpsDescription, messageResultFieldsLine} {
		low := strings.ToLower(text)
		for _, banned := range []string{"e.g.", "for example", "such as", "\"", "「"} {
			if strings.Contains(low, banned) {
				t.Fatalf("%q contains %q", text, banned)
			}
		}
	}
}
