package app

// Telegram channel (contracts/telegram.md): the person talks to their Primary Assistant from Telegram. The person
// creates a Telegram bot with BotFather and gives TOFI its token (sealed with the workspace secret vault). TOFI shows
// a one-time pairing code; the first Telegram user who sends "/start <code>" to that bot becomes the only accepted
// sender. Their messages land in the Primary Assistant's direct chat like messages typed in TOFI; the replies to those
// messages are sent back to the same Telegram chat. Everything else stays in TOFI.

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	telegramAPI         = "https://api.telegram.org"
	telegramSecretID    = "telegram-bot-token"
	telegramPollSeconds = 25
	telegramReplyTick   = 2 * time.Second
	telegramMaxText     = 4000 // Telegram's limit is 4096 characters
	telegramPairingTTL  = 30 * time.Minute
)

var telegramTokenPattern = regexp.MustCompile(`^[0-9]{5,15}:[A-Za-z0-9_-]{30,64}$`)

func migrateTelegram(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS telegram_link(id INTEGER PRIMARY KEY CHECK(id=1),sealed_token BLOB NOT NULL,bot_username TEXT NOT NULL,
 pairing_code TEXT NOT NULL DEFAULT '',pairing_expires TEXT NOT NULL DEFAULT '',user_id INTEGER NOT NULL DEFAULT 0,chat_id INTEGER NOT NULL DEFAULT 0,
 user_name TEXT NOT NULL DEFAULT '',pairing_misses INTEGER NOT NULL DEFAULT 0,update_offset INTEGER NOT NULL DEFAULT 0,reply_after INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS telegram_inbound(message_id TEXT PRIMARY KEY,update_id INTEGER NOT NULL,
 FOREIGN KEY(message_id) REFERENCES messages(id) ON DELETE CASCADE);`)
	return err
}

// telegramClient talks to the Bot API; tests replace it.
type telegramClient interface {
	call(ctx context.Context, token, method string, body any, out any) error
}

type telegramHTTP struct{ client *http.Client }

func (t telegramHTTP) call(ctx context.Context, token, method string, body any, out any) error {
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, telegramAPI+"/bot"+token+"/"+method, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return errors.New("telegram_unreachable") // never echo the URL: it carries the token
	}
	defer resp.Body.Close()
	var env struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&env); err != nil {
		return errors.New("telegram_bad_response")
	}
	if !env.OK {
		if env.ErrorCode == 401 || env.ErrorCode == 404 {
			return errTelegramToken
		}
		return fmt.Errorf("telegram_error_%d", env.ErrorCode)
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

var (
	errTelegramToken     = errors.New("telegram_token_rejected")
	errTelegramNotLinked = errors.New("telegram_not_linked")
)

type telegramRuntime struct {
	mu     sync.Mutex
	client telegramClient
	cancel context.CancelFunc
	done   chan struct{}
}

type telegramState struct {
	Linked         bool   `json:"linked"`
	BotUsername    string `json:"bot_username,omitempty"`
	Paired         bool   `json:"paired"`
	UserName       string `json:"user_name,omitempty"`
	PairingCode    string `json:"pairing_code,omitempty"`
	PairingExpires string `json:"pairing_expires,omitempty"`
}

func (s *Server) telegramAPI() telegramClient {
	s.telegram.mu.Lock()
	defer s.telegram.mu.Unlock()
	if s.telegram.client == nil {
		s.telegram.client = telegramHTTP{client: &http.Client{Timeout: (telegramPollSeconds + 15) * time.Second}}
	}
	return s.telegram.client
}

func (s *Server) telegramToken() (string, error) {
	var sealed []byte
	if err := s.store.db.QueryRow(`SELECT sealed_token FROM telegram_link WHERE id=1`).Scan(&sealed); err != nil {
		return "", errTelegramNotLinked
	}
	if s.secretVault == nil {
		return "", errors.New("secret vault unavailable")
	}
	return s.secretVault.reveal(secretRecord{ID: telegramSecretID, Ciphertext: sealed})
}

func (s *Store) telegramState() telegramState {
	var st telegramState
	var userID int64
	err := s.db.QueryRow(`SELECT bot_username,pairing_code,pairing_expires,user_id,user_name FROM telegram_link WHERE id=1`).Scan(&st.BotUsername, &st.PairingCode, &st.PairingExpires, &userID, &st.UserName)
	if err != nil {
		return telegramState{}
	}
	st.Linked, st.Paired = true, userID != 0
	if st.Paired {
		st.PairingCode, st.PairingExpires = "", ""
	}
	return st
}

// pairingCode is 128 random bits, sent as the deep link t.me/<bot>?start=<code>; guessing it is not practical.
func pairingCode() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

const telegramMaxPairingMisses = 5

// linkTelegram checks the token with getMe, seals it and starts pairing.
func (s *Server) linkTelegram(ctx context.Context, token string) (telegramState, error) {
	token = strings.TrimSpace(token)
	if !telegramTokenPattern.MatchString(token) {
		return telegramState{}, errTelegramToken
	}
	var me struct {
		Username string `json:"username"`
	}
	if err := s.telegramAPI().call(ctx, token, "getMe", map[string]any{}, &me); err != nil {
		return telegramState{}, err
	}
	if s.secretVault == nil {
		return telegramState{}, errors.New("secret vault unavailable")
	}
	sealed, err := s.secretVault.seal(telegramSecretID, token)
	if err != nil {
		return telegramState{}, err
	}
	expires := stampTime(time.Now().Add(telegramPairingTTL))
	if _, err = s.store.db.Exec(`INSERT INTO telegram_link(id,sealed_token,bot_username,pairing_code,pairing_expires,created_at) VALUES(1,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET sealed_token=excluded.sealed_token,bot_username=excluded.bot_username,pairing_code=excluded.pairing_code,pairing_expires=excluded.pairing_expires,pairing_misses=0,
		user_id=0,chat_id=0,user_name='',update_offset=0,reply_after=0`, sealed, me.Username, pairingCode(), expires, now()); err != nil {
		return telegramState{}, err
	}
	s.stopTelegram()
	s.startTelegram()
	return s.store.telegramState(), nil
}

func (s *Server) unlinkTelegram() {
	s.stopTelegram()
	_, _ = s.store.db.Exec(`DELETE FROM telegram_link WHERE id=1`)
}

type telegramUpdate struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		MessageID int64  `json:"message_id"`
		Text      string `json:"text"`
		Chat      struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
		From struct {
			ID        int64  `json:"id"`
			FirstName string `json:"first_name"`
			Username  string `json:"username"`
		} `json:"from"`
	} `json:"message"`
}

// telegramPoll reads updates once (long poll) and handles each.
func (s *Server) telegramPoll(ctx context.Context) error {
	token, err := s.telegramToken()
	if err != nil {
		return err
	}
	var offset int64
	_ = s.store.db.QueryRow(`SELECT update_offset FROM telegram_link WHERE id=1`).Scan(&offset)
	var updates []telegramUpdate
	if err = s.telegramAPI().call(ctx, token, "getUpdates", map[string]any{"offset": offset, "timeout": telegramPollSeconds, "allowed_updates": []string{"message"}}, &updates); err != nil {
		return err
	}
	for _, u := range updates {
		s.telegramHandle(ctx, token, u)
		_, _ = s.store.db.Exec(`UPDATE telegram_link SET update_offset=? WHERE id=1 AND update_offset<=?`, u.UpdateID+1, u.UpdateID)
	}
	return nil
}

func (s *Server) telegramSay(ctx context.Context, token string, chat int64, text string) {
	_ = s.telegramAPI().call(ctx, token, "sendMessage", map[string]any{"chat_id": chat, "text": text}, nil)
}

func (s *Server) telegramHandle(ctx context.Context, token string, u telegramUpdate) {
	m := u.Message
	if m == nil || m.Chat.Type != "private" || strings.TrimSpace(m.Text) == "" {
		return
	}
	var code, expires, name string
	var userID int64
	if s.store.db.QueryRow(`SELECT pairing_code,pairing_expires,user_id FROM telegram_link WHERE id=1`).Scan(&code, &expires, &userID) != nil {
		return
	}
	if userID == 0 {
		// Pairing: only "/start <code>" with the current, unexpired code binds a sender.
		fields := strings.Fields(m.Text)
		if len(fields) == 2 && fields[0] == "/start" && code != "" && fields[1] != code {
			// A wrong code: after a few, the code is withdrawn and a new one must be made in Tofi.
			_, _ = s.store.db.Exec(`UPDATE telegram_link SET pairing_misses=pairing_misses+1 WHERE id=1`)
			_, _ = s.store.db.Exec(`UPDATE telegram_link SET pairing_code='',pairing_expires='' WHERE id=1 AND pairing_misses>=?`, telegramMaxPairingMisses)
			return
		}
		if len(fields) == 2 && fields[0] == "/start" && code != "" && fields[1] == code && time.Now().Before(parseAttentionTime(expires)) {
			name = m.From.Username
			if name == "" {
				name = m.From.FirstName
			}
			var after int64
			_ = s.store.db.QueryRow(`SELECT COALESCE(MAX(seq),0) FROM messages`).Scan(&after)
			_, _ = s.store.db.Exec(`UPDATE telegram_link SET user_id=?,chat_id=?,user_name=?,pairing_code='',pairing_expires='',reply_after=? WHERE id=1 AND user_id=0`, m.From.ID, m.Chat.ID, name, after)
			s.telegramSay(ctx, token, m.Chat.ID, "Connected to Tofi.")
		}
		return
	}
	if m.From.ID != userID {
		return // not the paired person: say nothing
	}
	conv, err := s.primaryDM()
	if err != nil {
		s.telegramSay(ctx, token, m.Chat.ID, "No assistant is available. Open Tofi to set one up.")
		return
	}
	text := m.Text
	if len([]rune(text)) > 32000 {
		text = string([]rune(text)[:32000])
	}
	msg, runs, _, dup, err := s.store.addUserRunsSteeringOrigin(conv.ID, text, "telegram-"+s.telegramBotKey()+"-"+strconv.FormatInt(u.UpdateID, 10), []runSpec{{BotID: conv.BotID, Model: s.botModel(conv.BotID)}}, nil, "")
	if err != nil || dup {
		return
	}
	_, _ = s.store.db.Exec(`INSERT OR IGNORE INTO telegram_inbound(message_id,update_id) VALUES(?,?)`, msg.ID, u.UpdateID)
	s.cancelInactiveRuns()
	for _, run := range runs {
		s.enqueue(conv, run)
	}
	if len(runs) == 0 {
		s.startConversationWorker(conv.ID)
	}
}

// telegramBotKey names the linked Telegram bot, so update ids of a relinked bot never collide with older ones.
func (s *Server) telegramBotKey() string {
	var name string
	_ = s.store.db.QueryRow(`SELECT bot_username FROM telegram_link WHERE id=1`).Scan(&name)
	return name
}

func (s *Server) botModel(botID string) string {
	var model string
	_ = s.store.db.QueryRow(`SELECT model FROM bots WHERE id=?`, botID).Scan(&model)
	return model
}

func (s *Server) primaryDM() (Conversation, error) {
	botID, err := s.store.PrimaryBotID()
	if err != nil || botID == "" {
		return Conversation{}, errors.New("no primary assistant")
	}
	var id string
	if err = s.store.db.QueryRow(`SELECT c.id FROM bots b JOIN conversations c ON c.id=b.dm_conversation_id WHERE b.id=? AND c.kind='dm' AND c.user_visible=1 AND b.archived=0`, botID).Scan(&id); err != nil {
		return Conversation{}, err
	}
	return s.store.GetConversation(id)
}

// telegramReplies sends the Bot's replies to messages that came from Telegram.
func (s *Server) telegramReplies(ctx context.Context) {
	token, err := s.telegramToken()
	if err != nil {
		return
	}
	var chat, after int64
	if s.store.db.QueryRow(`SELECT chat_id,reply_after FROM telegram_link WHERE id=1 AND user_id<>0`).Scan(&chat, &after) != nil {
		return
	}
	rows, err := s.store.db.Query(`SELECT m.seq,m.content FROM messages m JOIN runs r ON r.id=m.run_id JOIN telegram_inbound t ON t.message_id=r.trigger_message_id
		WHERE m.conversation_id=r.conversation_id AND m.role='assistant' AND m.kind IN ('','message') AND m.seq>? AND trim(m.content)<>'' AND r.status IN ('completed','done','failed','interrupted','cancelled','waiting')
		ORDER BY m.seq LIMIT 20`, after)
	if err != nil {
		return
	}
	type out struct {
		seq  int64
		text string
	}
	var list []out
	for rows.Next() {
		var o out
		if rows.Scan(&o.seq, &o.text) == nil {
			list = append(list, o)
		}
	}
	rows.Close()
	for _, o := range list {
		text := readReplyMarkerBodyTG(o.text)
		for len([]rune(text)) > 0 {
			part := []rune(text)
			if len(part) > telegramMaxText {
				part = part[:telegramMaxText]
			}
			if err := s.telegramAPI().call(ctx, token, "sendMessage", map[string]any{"chat_id": chat, "text": string(part)}, nil); err != nil {
				return // try again next tick
			}
			text = string([]rune(text)[len(part):])
		}
		_, _ = s.store.db.Exec(`UPDATE telegram_link SET reply_after=? WHERE id=1 AND reply_after<?`, o.seq, o.seq)
	}
}

func readReplyMarkerBodyTG(content string) string {
	if loc := replyMarkerPattern.FindStringIndex(content); loc != nil {
		return strings.TrimSpace(content[loc[1]:])
	}
	return content
}

func (s *Server) startTelegram() {
	s.telegram.mu.Lock()
	defer s.telegram.mu.Unlock()
	if s.store == nil || s.telegram.cancel != nil {
		return
	}
	var one int
	if s.store.db.QueryRow(`SELECT 1 FROM telegram_link WHERE id=1`).Scan(&one) != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.telegram.cancel, s.telegram.done = cancel, make(chan struct{})
	done := s.telegram.done
	go func() {
		defer close(done)
		go func() {
			ticker := time.NewTicker(telegramReplyTick)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					s.telegramReplies(ctx)
				}
			}
		}()
		backoff := time.Second
		for ctx.Err() == nil {
			err := s.telegramPoll(ctx)
			if errors.Is(err, errTelegramNotLinked) || errors.Is(err, errTelegramToken) {
				// Gone or rejected: clear the runtime so a new link can start it again.
				cancel()
				s.telegram.mu.Lock()
				if s.telegram.done == done {
					s.telegram.cancel, s.telegram.done = nil, nil
				}
				s.telegram.mu.Unlock()
				return
			}
			if err != nil {
				select {
				case <-ctx.Done():
					return
				case <-time.After(backoff):
				}
				backoff = min(backoff*2, time.Minute)
				continue
			}
			backoff = time.Second
		}
	}()
}

func (s *Server) stopTelegram() {
	s.telegram.mu.Lock()
	cancel, done := s.telegram.cancel, s.telegram.done
	s.telegram.cancel, s.telegram.done = nil, nil
	s.telegram.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// routeTelegram:
//
//	GET    /api/telegram          {linked,bot_username,paired,user_name,pairing_code,pairing_expires}
//	PUT    /api/telegram          {"token"} -> the state with a pairing code
//	POST   /api/telegram/pairing  a new pairing code (unpairs the current sender)
//	DELETE /api/telegram          204
func (s *Server) routeTelegram(w http.ResponseWriter, r *http.Request, path string) bool {
	if path != "telegram" && path != "telegram/pairing" {
		return false
	}
	switch {
	case path == "telegram" && r.Method == http.MethodGet:
		writeJSON(w, 200, s.store.telegramState())
	case path == "telegram" && r.Method == http.MethodPut:
		var in struct {
			Token string `json:"token"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&in) != nil {
			writeErr(w, 400, "bad_json", "invalid body")
			return true
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		state, err := s.linkTelegram(ctx, in.Token)
		switch {
		case errors.Is(err, errTelegramToken):
			writeErr(w, 400, "telegram_token_rejected", "Telegram did not accept this bot token")
		case err != nil:
			writeErr(w, 502, "telegram_unreachable", "Telegram could not be reached")
		default:
			writeJSON(w, 200, state)
		}
	case path == "telegram/pairing" && r.Method == http.MethodPost:
		res, err := s.store.db.Exec(`UPDATE telegram_link SET pairing_code=?,pairing_expires=?,pairing_misses=0,user_id=0,chat_id=0,user_name='' WHERE id=1`, pairingCode(), stampTime(time.Now().Add(telegramPairingTTL)))
		if n, _ := res.RowsAffected(); err != nil || n == 0 {
			writeErr(w, 409, "telegram_not_linked", "no Telegram bot is linked")
			return true
		}
		s.startTelegram()
		writeJSON(w, 200, s.store.telegramState())
	case path == "telegram" && r.Method == http.MethodDelete:
		s.unlinkTelegram()
		w.WriteHeader(http.StatusNoContent)
	default:
		writeErr(w, 405, "method_not_allowed", "method not allowed")
	}
	return true
}
