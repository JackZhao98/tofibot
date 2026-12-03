package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type sentPush struct {
	sub     string
	item    DeliveryItem
	urgency string
}

func pushServer(t *testing.T, status int) (*Server, *[]sentPush) {
	t.Helper()
	old := attentionSettle
	attentionSettle = 0
	t.Cleanup(func() { attentionSettle = old })
	srv := notifServer(t)
	var mu sync.Mutex
	sent := &[]sentPush{}
	srv.webPush.send = func(_ context.Context, sub pushSubscription, payload []byte, urgency string, keys pushKeys) (int, error) {
		if keys.Public == "" || keys.Private == "" {
			t.Fatal("no VAPID keys")
		}
		var it DeliveryItem
		if err := json.Unmarshal(payload, &it); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		*sent = append(*sent, sentPush{sub: sub.Label, item: it, urgency: urgency})
		mu.Unlock()
		return status, nil
	}
	return srv, sent
}

func subscribePush(t *testing.T, srv *Server, label, endpoint string, content bool) string {
	t.Helper()
	body := `{"endpoint":"` + endpoint + `","keys":{"p256dh":"k","auth":"a"},"label":"` + label + `","content":` + map[bool]string{true: "true", false: "false"}[content] + `}`
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/api/push/subscriptions", strings.NewReader(body)))
	if w.Code != 200 {
		t.Fatalf("subscribe %d %s", w.Code, w.Body.String())
	}
	var sub pushSubscription
	_ = json.Unmarshal(w.Body.Bytes(), &sub)
	return sub.ID
}

func TestWebPushSendsDeliveryItemsOnceAndHonoursContent(t *testing.T) {
	srv, sent := pushServer(t, 201)
	bot, err := srv.store.CreateBot("Ada", "", "model")
	if err != nil {
		t.Fatal(err)
	}
	seedReply(t, srv.store, bot.DMConversationID, bot.ID, 1, "before any device")
	subscribePush(t, srv, "phone", "https://push.example.com/a", true)
	subscribePush(t, srv, "laptop", "https://push.example.com/b", false)
	srv.pushTick(context.Background()) // first tick takes the tail: older rows are not replayed
	if len(*sent) != 0 {
		t.Fatalf("replayed old rows: %+v", *sent)
	}
	seedReply(t, srv.store, bot.DMConversationID, bot.ID, 2, "the report is ready")
	srv.pushTick(context.Background())
	if len(*sent) != 2 {
		t.Fatalf("want one push per device, got %+v", *sent)
	}
	for _, p := range *sent {
		want := map[string]string{"phone": "the report is ready", "laptop": ""}[p.sub]
		if p.item.Preview != want || p.item.ConversationID != bot.DMConversationID || p.item.Title == "" {
			t.Fatalf("%s got %+v", p.sub, p.item)
		}
	}
	srv.pushTick(context.Background())
	if len(*sent) != 2 {
		t.Fatalf("sent twice: %+v", *sent)
	}
}

func TestWebPushDropsGoneSubscriptionsAndRejectsLocalEndpoints(t *testing.T) {
	srv, _ := pushServer(t, http.StatusGone)
	bot, _ := srv.store.CreateBot("Ada", "", "model")
	subscribePush(t, srv, "phone", "https://push.example.com/a", true)
	srv.pushTick(context.Background())
	seedReply(t, srv.store, bot.DMConversationID, bot.ID, 1, "hi")
	srv.pushTick(context.Background())
	subs, _ := srv.store.pushSubscriptions()
	if len(subs) != 0 {
		t.Fatalf("410 kept: %+v", subs)
	}
	for _, endpoint := range []string{"http://push.example.com/a", "https://localhost/x", "https://10.0.0.5/x", "https://printer.local/x"} {
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/api/push/subscriptions", strings.NewReader(`{"endpoint":"`+endpoint+`","keys":{"p256dh":"k","auth":"a"}}`)))
		if w.Code != 400 {
			t.Fatalf("%s accepted: %d", endpoint, w.Code)
		}
	}
}

func TestWebPushSubscriptionsStayInTheirWorkspace(t *testing.T) {
	a, sentA := pushServer(t, 201)
	b, sentB := pushServer(t, 201)
	subscribePush(t, a, "a-phone", "https://push.example.com/a", true)
	a.pushTick(context.Background())
	b.pushTick(context.Background())
	bot, _ := b.store.CreateBot("Bo", "", "model")
	seedReply(t, b.store, bot.DMConversationID, bot.ID, 1, "for b only")
	a.pushTick(context.Background())
	b.pushTick(context.Background())
	if len(*sentA) != 0 || len(*sentB) != 0 {
		t.Fatalf("crossed workspaces: a=%+v b=%+v", *sentA, *sentB)
	}
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/push/key", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "public_key") {
		t.Fatalf("key %d %s", w.Code, w.Body.String())
	}
}
