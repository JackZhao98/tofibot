package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

type fakeTelegram struct {
	mu      sync.Mutex
	updates []telegramUpdate
	sent    []string
}

func (f *fakeTelegram) call(_ context.Context, token, method string, body any, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch method {
	case "getMe":
		return json.Unmarshal([]byte(`{"username":"tofi_test_bot"}`), out)
	case "getUpdates":
		raw, _ := json.Marshal(f.updates)
		f.updates = nil
		return json.Unmarshal(raw, out)
	case "sendMessage":
		b, _ := json.Marshal(body)
		f.sent = append(f.sent, string(b))
	}
	return nil
}

func tgUpdate(id, from int64, text string) telegramUpdate {
	var u telegramUpdate
	_ = json.Unmarshal([]byte(`{"update_id":`+tgItoa(id)+`,"message":{"message_id":1,"text":`+tgQuote(text)+`,"chat":{"id":`+tgItoa(from)+`,"type":"private"},"from":{"id":`+tgItoa(from)+`,"first_name":"P"}}}`), &u)
	return u
}

func tgItoa(n int64) string   { b, _ := json.Marshal(n); return string(b) }
func tgQuote(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestTelegramPairsOneSenderAndRoundTrips(t *testing.T) {
	srv := notifServer(t)
	fake := &fakeTelegram{}
	srv.telegram.client = fake
	bot, _ := srv.store.CreateBot("Ada", "", "model")
	state, err := srv.linkTelegram(context.Background(), "123456789:"+strings.Repeat("a", 35))
	if err != nil || !state.Linked || state.PairingCode == "" || state.BotUsername != "tofi_test_bot" {
		t.Fatalf("link %+v %v", state, err)
	}
	srv.stopTelegram() // drive by hand
	if _, err = srv.linkTelegram(context.Background(), "not a token"); err != errTelegramToken {
		t.Fatalf("bad token: %v", err)
	}
	srv.stopTelegram()
	state = srv.store.telegramState()
	fake.updates = []telegramUpdate{tgUpdate(1, 42, "/start 000000"), tgUpdate(2, 42, "/start "+state.PairingCode), tgUpdate(3, 99, "/start "+state.PairingCode), tgUpdate(4, 99, "stranger here"), tgUpdate(5, 42, "hello from telegram")}
	if err = srv.telegramPoll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := srv.store.telegramState(); !st.Paired || st.PairingCode != "" {
		t.Fatalf("pairing %+v", st)
	}
	text := visibleTextTG(t, srv.store, bot.DMConversationID)
	if !strings.Contains(text, "hello from telegram") || strings.Contains(text, "stranger") {
		t.Fatalf("dm: %q", text)
	}
	var runID, trigger string
	if err = srv.store.db.QueryRow(`SELECT id,trigger_message_id FROM runs WHERE conversation_id=? ORDER BY created_at DESC LIMIT 1`, bot.DMConversationID).Scan(&runID, &trigger); err != nil {
		t.Fatal(err)
	}
	var seq int64
	_ = srv.store.db.QueryRow(`SELECT MAX(seq)+1 FROM messages WHERE conversation_id=?`, bot.DMConversationID).Scan(&seq)
	postStoredMessage(t, srv.store, Message{ID: "reply-1", ConversationID: bot.DMConversationID, Seq: seq, Role: "assistant", SenderBotID: bot.ID, RunID: runID, Content: "hi back"})
	_, _ = srv.store.db.Exec(`UPDATE runs SET status='completed' WHERE id=?`, runID)
	srv.telegramReplies(context.Background())
	srv.telegramReplies(context.Background())
	joined := strings.Join(fake.sent, "\n")
	if strings.Count(joined, "hi back") != 1 || !strings.Contains(joined, `"chat_id":42`) || strings.Contains(joined, `"chat_id":99`) {
		t.Fatalf("sent: %s", joined)
	}
}

func visibleTextTG(t *testing.T, s *Store, conv string) string {
	t.Helper()
	msgs, _, err := s.Messages(conv, 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Content + "\n")
	}
	return b.String()
}
