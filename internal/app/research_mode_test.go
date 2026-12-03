package app

import (
	"strings"
	"testing"
)

func TestResearchModeReachesOnlyItsRun(t *testing.T) {
	srv := notifServer(t)
	bot, _ := srv.store.CreateBot("Ada", "", "model")
	c, _ := srv.store.GetConversation(bot.DMConversationID)
	m, runs, _, err := srv.store.AddUserRuns(c.ID, "compare heat pumps", "c1", []runSpec{{BotID: bot.ID, Model: "model"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = srv.store.setMessageMode(m.ID, messageModeResearch); err != nil {
		t.Fatal(err)
	}
	if _, system := srv.buildContextPartsWith(c, runs[0], bot, nil); !strings.Contains(system, "deep research mode") {
		t.Fatal("research guidance missing")
	}
	_, _ = srv.store.db.Exec(`UPDATE runs SET status='completed' WHERE id=?`, runs[0].ID)
	_, plain, _, _ := srv.store.AddUserRuns(c.ID, "thanks", "c2", []runSpec{{BotID: bot.ID, Model: "model"}})
	if _, system := srv.buildContextPartsWith(c, plain[0], bot, nil); strings.Contains(system, "deep research mode") {
		t.Fatal("research guidance leaked into an ordinary message")
	}
	if validMessageMode("debug") {
		t.Fatal("unknown mode accepted")
	}
}

func TestResearchPrefix(t *testing.T) {
	for in, want := range map[string]string{"/research heat pumps": "heat pumps", "  /Research\nheat": "heat"} {
		if got, ok := researchPrefix(in); !ok || got != want {
			t.Fatalf("%q -> %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"/research", "/research   ", "/researcher x", "please /research x"} {
		if _, ok := researchPrefix(in); ok {
			t.Fatalf("%q accepted", in)
		}
	}
}
