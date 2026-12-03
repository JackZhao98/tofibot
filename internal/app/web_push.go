package app

// Web Push: the third outlet of server-side notifications (contract
// contracts/notifications-delivery.md section 9). It adds no rule: a per
// workspace pump reads new attention rows, runs them through deliveryView (the
// same function the web notifier and the Mac app read), and sends each item to
// the devices this account subscribed. Subscriptions live in the account's own
// database, so no push crosses accounts. The VAPID key pair is made once per
// workspace; its private half is sealed with the workspace secret vault.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
)

const (
	webPushTick      = 3 * time.Second
	webPushTTL       = 10 * 60 // seconds; the web notifier drops items older than 10 minutes
	webPushBatch     = 100
	webPushMaxFails  = 5
	webPushSubject   = "mailto:notifications@tofibot.invalid"
	webPushKeySecret = "web-push-vapid"
)

func migrateWebPush(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS push_keys(id INTEGER PRIMARY KEY CHECK(id=1),public_key TEXT NOT NULL,sealed_private BLOB NOT NULL,created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS push_subscriptions(id TEXT PRIMARY KEY,endpoint TEXT NOT NULL UNIQUE,p256dh TEXT NOT NULL,auth TEXT NOT NULL,label TEXT NOT NULL DEFAULT '',content INTEGER NOT NULL DEFAULT 1,created_at TEXT NOT NULL,last_ok_at TEXT NOT NULL DEFAULT '',fail_count INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS push_cursor(id INTEGER PRIMARY KEY CHECK(id=1),after INTEGER NOT NULL);`)
	return err
}

type pushSubscription struct {
	ID        string `json:"id"`
	Endpoint  string `json:"-"`
	P256dh    string `json:"-"`
	Auth      string `json:"-"`
	Label     string `json:"label"`
	Content   bool   `json:"content"`
	CreatedAt string `json:"created_at"`
	LastOKAt  string `json:"last_ok_at,omitempty"`
}

// pushSender sends one encrypted message; tests replace it.
type pushSender func(ctx context.Context, sub pushSubscription, payload []byte, urgency string, keys pushKeys) (status int, err error)

type pushKeys struct{ Public, Private string }

type webPushRuntime struct {
	mu     sync.Mutex
	send   pushSender
	every  time.Duration
	cancel context.CancelFunc
	done   chan struct{}
	keys   *pushKeys
}

func defaultPushSender(ctx context.Context, sub pushSubscription, payload []byte, urgency string, keys pushKeys) (int, error) {
	resp, err := webpush.SendNotificationWithContext(ctx, payload, &webpush.Subscription{Endpoint: sub.Endpoint, Keys: webpush.Keys{P256dh: sub.P256dh, Auth: sub.Auth}}, &webpush.Options{
		Subscriber: webPushSubject, VAPIDPublicKey: keys.Public, VAPIDPrivateKey: keys.Private, TTL: webPushTTL, Urgency: webpush.Urgency(urgency),
		HTTPClient: &http.Client{Timeout: 15 * time.Second},
	})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}

// pushKeyPair returns the workspace VAPID keys, making them on first use.
func (s *Server) pushKeyPair() (pushKeys, error) {
	s.webPush.mu.Lock()
	defer s.webPush.mu.Unlock()
	if s.webPush.keys != nil {
		return *s.webPush.keys, nil
	}
	if s.secretVault == nil {
		return pushKeys{}, errors.New("secret vault unavailable")
	}
	var public string
	var sealed []byte
	err := s.store.db.QueryRow(`SELECT public_key,sealed_private FROM push_keys WHERE id=1`).Scan(&public, &sealed)
	if err == sql.ErrNoRows {
		private, pub, genErr := webpush.GenerateVAPIDKeys()
		if genErr != nil {
			return pushKeys{}, genErr
		}
		if sealed, err = s.secretVault.seal(webPushKeySecret, private); err != nil {
			return pushKeys{}, err
		}
		if _, err = s.store.db.Exec(`INSERT OR IGNORE INTO push_keys(id,public_key,sealed_private,created_at) VALUES(1,?,?,?)`, pub, sealed, now()); err != nil {
			return pushKeys{}, err
		}
		// Another writer may have won the insert; read back what is stored.
		err = s.store.db.QueryRow(`SELECT public_key,sealed_private FROM push_keys WHERE id=1`).Scan(&public, &sealed)
	}
	if err != nil {
		return pushKeys{}, err
	}
	private, err := s.secretVault.reveal(secretRecord{ID: webPushKeySecret, Ciphertext: sealed})
	if err != nil {
		return pushKeys{}, err
	}
	s.webPush.keys = &pushKeys{Public: public, Private: private}
	return *s.webPush.keys, nil
}

func (st *Store) pushSubscriptions() ([]pushSubscription, error) {
	rows, err := st.db.Query(`SELECT id,endpoint,p256dh,auth,label,content,created_at,last_ok_at FROM push_subscriptions ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []pushSubscription{}
	for rows.Next() {
		var p pushSubscription
		var content int
		if err := rows.Scan(&p.ID, &p.Endpoint, &p.P256dh, &p.Auth, &p.Label, &content, &p.CreatedAt, &p.LastOKAt); err != nil {
			return nil, err
		}
		p.Content = content != 0
		out = append(out, p)
	}
	return out, rows.Err()
}

// pushTick sends the items of attention rows written since the last tick.
func (s *Server) pushTick(ctx context.Context) {
	subs, err := s.store.pushSubscriptions()
	if err != nil || len(subs) == 0 {
		// No device: keep the cursor at the tail so a later subscription does not replay old rows.
		if err == nil {
			if tail, tailErr := s.store.attentionTail(); tailErr == nil {
				_, _ = s.store.db.Exec(`INSERT INTO push_cursor(id,after) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET after=excluded.after`, tail)
			}
		}
		return
	}
	var after int64
	if err := s.store.db.QueryRow(`SELECT after FROM push_cursor WHERE id=1`).Scan(&after); err == sql.ErrNoRows {
		tail, tailErr := s.store.attentionTail()
		if tailErr != nil {
			return
		}
		_, _ = s.store.db.Exec(`INSERT OR IGNORE INTO push_cursor(id,after) VALUES(1,?)`, tail)
		return
	} else if err != nil {
		return
	}
	rows, err := s.store.attentionAfter(after, webPushBatch)
	if err != nil || len(rows) == 0 {
		return
	}
	// Settle like the long poll: leave rows younger than the settle time for the next tick, so a burst lands in
	// one item and other devices have time to move the read cursor.
	cut := len(rows)
	for cut > 0 && time.Since(parseAttentionTime(rows[cut-1].CreatedAt)) < attentionSettle {
		cut--
	}
	if cut == 0 {
		return
	}
	rows = rows[:cut]
	keys, err := s.pushKeyPair()
	if err != nil {
		logTaskError("web push keys", err)
		return
	}
	withContent, err := s.store.deliveryViewItems(rows, after, true)
	if err != nil {
		return
	}
	withoutContent, err := s.store.deliveryViewItems(rows, after, false)
	if err != nil {
		return
	}
	for _, sub := range subs {
		items := withContent
		if !sub.Content {
			items = withoutContent
		}
		for _, item := range items {
			s.sendPush(ctx, sub, item, keys)
		}
	}
	_, _ = s.store.db.Exec(`UPDATE push_cursor SET after=? WHERE id=1 AND after<?`, rows[len(rows)-1].ID, rows[len(rows)-1].ID)
}

func (st *Store) deliveryViewItems(rows []AttentionRow, after int64, content bool) ([]DeliveryItem, error) {
	items, language, err := st.deliveryView(rows, after, content)
	for i := range items {
		items[i].Language = language
	}
	return items, err
}

func (s *Server) sendPush(ctx context.Context, sub pushSubscription, item DeliveryItem, keys pushKeys) {
	payload, err := json.Marshal(item)
	if err != nil {
		return
	}
	urgency := "normal"
	switch {
	case item.Kind == attentionNeedsYou:
		urgency = "high"
	case item.Quiet:
		urgency = "low"
	}
	status, err := s.webPush.send(ctx, sub, payload, urgency, keys)
	switch {
	case err == nil && status >= 200 && status < 300:
		_, _ = s.store.db.Exec(`UPDATE push_subscriptions SET last_ok_at=?,fail_count=0 WHERE id=?`, now(), sub.ID)
	case status == http.StatusNotFound || status == http.StatusGone:
		// The browser dropped the subscription.
		_, _ = s.store.db.Exec(`DELETE FROM push_subscriptions WHERE id=?`, sub.ID)
	default:
		_, _ = s.store.db.Exec(`UPDATE push_subscriptions SET fail_count=fail_count+1 WHERE id=?`, sub.ID)
		_, _ = s.store.db.Exec(`DELETE FROM push_subscriptions WHERE id=? AND fail_count>=?`, sub.ID, webPushMaxFails)
	}
}

func (s *Server) startWebPush() {
	if s.store == nil || s.webPush.cancel != nil {
		return
	}
	if s.webPush.send == nil {
		s.webPush.send = defaultPushSender
	}
	every := s.webPush.every
	if every <= 0 {
		every = webPushTick
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.webPush.cancel, s.webPush.done = cancel, make(chan struct{})
	go func() {
		defer close(s.webPush.done)
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.pushTick(ctx)
			}
		}
	}()
}

func (s *Server) stopWebPush() {
	if s.webPush.cancel == nil {
		return
	}
	s.webPush.cancel()
	<-s.webPush.done
	s.webPush.cancel = nil
}

// validPushEndpoint accepts only an https push service URL (no local or plain-http target).
func validPushEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || len(raw) > 2048 {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host != "localhost" && !strings.HasSuffix(host, ".localhost") && !strings.HasSuffix(host, ".local") && net.ParseIP(host) == nil
}

// routeWebPush serves the device side:
//
//	GET    /api/push/key                 {"public_key": "..."}
//	GET    /api/push/subscriptions       {"subscriptions": [...]}
//	POST   /api/push/subscriptions       {"endpoint","keys":{"p256dh","auth"},"label","content"} -> the row
//	PATCH  /api/push/subscriptions/{id}  {"content": bool}
//	DELETE /api/push/subscriptions/{id}  (also by endpoint: DELETE /api/push/subscriptions?endpoint=...)
func (s *Server) routeWebPush(w http.ResponseWriter, r *http.Request, path string) bool {
	if path != "push/key" && path != "push/subscriptions" && !strings.HasPrefix(path, "push/subscriptions/") {
		return false
	}
	if path == "push/key" {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
			return true
		}
		keys, err := s.pushKeyPair()
		if err != nil {
			writeErr(w, http.StatusServiceUnavailable, "push_unavailable", "push keys unavailable")
			return true
		}
		writeJSON(w, http.StatusOK, map[string]string{"public_key": keys.Public})
		return true
	}
	id := strings.TrimPrefix(strings.TrimPrefix(path, "push/subscriptions"), "/")
	switch {
	case id == "" && r.Method == http.MethodGet:
		subs, err := s.store.pushSubscriptions()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "storage", "subscriptions unavailable")
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"subscriptions": subs})
	case id == "" && r.Method == http.MethodPost:
		var in struct {
			Endpoint string `json:"endpoint"`
			Keys     struct {
				P256dh string `json:"p256dh"`
				Auth   string `json:"auth"`
			} `json:"keys"`
			Label   string `json:"label"`
			Content *bool  `json:"content"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&in); err != nil || !validPushEndpoint(in.Endpoint) || in.Keys.P256dh == "" || in.Keys.Auth == "" || len(in.Keys.P256dh) > 256 || len(in.Keys.Auth) > 128 {
			writeErr(w, http.StatusBadRequest, "invalid_subscription", "a push subscription needs an https endpoint and keys")
			return true
		}
		content := in.Content == nil || *in.Content
		label := strings.TrimSpace(in.Label)
		if len([]rune(label)) > 80 {
			label = string([]rune(label)[:80])
		}
		sub := pushSubscription{ID: uuid.NewString(), Endpoint: in.Endpoint, P256dh: in.Keys.P256dh, Auth: in.Keys.Auth, Label: label, Content: content, CreatedAt: now()}
		_, err := s.store.db.Exec(`INSERT INTO push_subscriptions(id,endpoint,p256dh,auth,label,content,created_at) VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(endpoint) DO UPDATE SET p256dh=excluded.p256dh,auth=excluded.auth,label=excluded.label,content=excluded.content,fail_count=0`,
			sub.ID, sub.Endpoint, sub.P256dh, sub.Auth, sub.Label, boolInt(content), sub.CreatedAt)
		if err == nil {
			err = s.store.db.QueryRow(`SELECT id,created_at FROM push_subscriptions WHERE endpoint=?`, sub.Endpoint).Scan(&sub.ID, &sub.CreatedAt)
		}
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "storage", "subscription not saved")
			return true
		}
		s.startWebPush()
		writeJSON(w, http.StatusOK, sub)
	case id == "" && r.Method == http.MethodDelete:
		endpoint := r.URL.Query().Get("endpoint")
		if endpoint == "" {
			writeErr(w, http.StatusBadRequest, "invalid_subscription", "endpoint required")
			return true
		}
		_, _ = s.store.db.Exec(`DELETE FROM push_subscriptions WHERE endpoint=?`, endpoint)
		w.WriteHeader(http.StatusNoContent)
	case id != "" && r.Method == http.MethodDelete:
		_, _ = s.store.db.Exec(`DELETE FROM push_subscriptions WHERE id=?`, id)
		w.WriteHeader(http.StatusNoContent)
	case id != "" && r.Method == http.MethodPatch:
		var in struct {
			Content *bool `json:"content"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&in); err != nil || in.Content == nil {
			writeErr(w, http.StatusBadRequest, "invalid_subscription", "content required")
			return true
		}
		res, err := s.store.db.Exec(`UPDATE push_subscriptions SET content=? WHERE id=?`, boolInt(*in.Content), id)
		if n, _ := res.RowsAffected(); err != nil || n == 0 {
			writeErr(w, http.StatusNotFound, "not_found", "no such subscription")
			return true
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	}
	return true
}
