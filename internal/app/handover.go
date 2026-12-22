package app

// Bot-initiated handover cards ride the same durable questions rendezvous as
// every other human question (see questions.go): the run suspends, survives a
// restart, expires, refuses hidden conversations through requireHumanPresent,
// and the card renders through ui/src/QuestionCard.tsx. Two card types:
//
//	takeover   - the person acts on the Bot's shared computer screen.
//	connection - the person connects an OAuth service from chat.
//
// The answer of either is only a short enumerated word. Nothing the person
// types, copies or sees on the remote screen is ever part of an answer, a
// result, an event or a table: the input path (computer_control.go) goes from
// the browser to the guest and never touches the model-facing run.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

const (
	takeoverDone   = "done"
	takeoverCannot = "cannot"

	connectionConnected = "connected"
	connectionFailed    = "failed"
	connectionDeclined  = "declined"

	// The guest collects a desktop that nobody touched for 15 minutes; a
	// takeover card must not outlive the desktop it points at.
	defaultTakeoverWait = 10 * time.Minute
	maxTakeoverWait     = 14 * time.Minute
)

func isHandoverType(t string) bool { return t == questionTakeover || t == questionConnection }

func handoverAnswerAllowed(qtype, v string) bool {
	switch qtype {
	case questionTakeover:
		return v == takeoverDone || v == takeoverCannot
	case questionConnection:
		return v == connectionConnected || v == connectionFailed || v == connectionDeclined
	}
	return false
}

func normalizeHandover(x askQuestionInput) (askQuestionInput, error) {
	if utf8.RuneCountInString(x.Question) > 500 {
		return x, errors.New("question must be at most 500 characters")
	}
	if len(x.Options) > 0 || len(x.Fields) > 0 || x.Approval != nil || x.MinSelections != 0 || x.MaxSelections != 0 {
		return x, errors.New("a handover card takes no options, fields or approval details")
	}
	x.Options = nil
	switch x.Type {
	case questionTakeover:
		site := strings.TrimSpace(x.SourceURL)
		if site != "" && !strings.Contains(site, "://") {
			site = "https://" + site
		}
		u, err := formSourceURL(site)
		if err != nil {
			return x, errors.New("site must be the website's address")
		}
		// Only the origin is stored: paths and queries can carry page state.
		x.SourceURL, x.Target = formOrigin(u), ""
	case questionConnection:
		x.Target = strings.TrimSpace(x.Target)
		if x.Target == "" || utf8.RuneCountInString(x.Target) > 128 {
			return x, errors.New("service is required")
		}
		x.SourceURL = ""
	}
	return x, nil
}

// handoverResult is the only model-visible form of a handover card. It states
// the outcome in words and carries no content from the person.
func handoverResult(q Question) string {
	out := map[string]any{}
	answer := ""
	if q.Status == questionAnswered {
		_ = json.Unmarshal(q.Answer, &answer)
	}
	switch {
	case q.Type == questionTakeover && answer == takeoverDone:
		out["status"], out["completed"] = "handed_back", true
		out["message"] = "The person finished their part on the Bot computer and returned control. Nothing they typed, copied or saw is shared with you. Reinspect the screen now and continue from its actual state; reload or navigate first if the page may be stale. If it still needs them for the same step (still signed out, the check still showing), call request_takeover once more and say exactly what is still missing; do not work around it. If it is still blocked after that, report the blocker instead."
	case q.Type == questionTakeover && answer == takeoverCannot:
		out["status"], out["completed"] = "declined", false
		out["message"] = "The person could not or chose not to do this step. Do not request the same handover again; report the blocker."
	case q.Type == questionConnection && answer == connectionConnected:
		out["status"], out["connected"] = "connected", true
		out["message"] = "The person connected the service. Its tools may only appear from your next turn; check what the service now offers before relying on it."
	case q.Type == questionConnection && answer == connectionFailed:
		out["status"], out["connected"] = "failed", false
		out["message"] = "The connection attempt failed. Do not retry on your own; report the blocker and let the person start again."
	case q.Type == questionConnection && answer == connectionDeclined:
		out["status"], out["connected"] = "declined", false
		out["message"] = "The person chose not to connect this service. Continue without it or report the blocker."
	case q.Status == questionExpired:
		out["status"] = "expired"
		out["message"] = "The person did not respond within the window. Do not repeat the request; report that this step is waiting on them."
	default:
		out["status"] = questionCancelled
		out["message"] = "The request was withdrawn without an answer. Do not repeat it; report that this step is waiting on the person."
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func (s *Server) takeoverTool(c Conversation, r Run) Tool {
	return Tool{Name: "request_takeover", Description: "Hand the Bot computer's screen to the person for one step that only they can perform or that must stay private from you, because the website requires their own identity, possession or presence: signing in to their account, a verification code sent to their device, a human check, or confirming a payment or consent in their name. Request it as soon as the page shows such a step; do not retry or work around it first. Leave the browser on the page where their step begins. The run suspends while they act and survives a restart. The result says only handed_back, declined, cancelled or expired; you never see what they typed or saw, so afterwards reinspect the page and continue from its actual state. Do not use it for anything you can do yourself, and never ask for secrets in chat instead. The window is at most 14 minutes.", Parameters: objectSchema(map[string]any{
		"question":           map[string]any{"type": "string", "description": "What the person needs to do, in one or two plain sentences"},
		"site":               map[string]any{"type": "string", "description": "The website where the step happens"},
		"expires_in_seconds": map[string]any{"type": "integer", "minimum": 0, "maximum": int(maxTakeoverWait / time.Second), "description": "Response window in seconds; omitted or 0 means 10 minutes, at most 14 minutes."},
	}, []string{"question", "site"}), Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := requireHumanPresent(c); err != nil {
			return "", err
		}
		var arg struct {
			Question         string `json:"question"`
			Site             string `json:"site"`
			ExpiresInSeconds int    `json:"expires_in_seconds"`
		}
		if json.Unmarshal(raw, &arg) != nil {
			return "", ErrQuestionInvalidAnswer
		}
		if s.computer() == nil {
			return "", tooloutcome.New(tooloutcome.Permanent, "no_shared_computer", "not_executed", "There is no Bot computer to hand over; explain the blocker in your reply.", "explain_blocker").Err()
		}
		if arg.ExpiresInSeconds < 0 || arg.ExpiresInSeconds > int(maxTakeoverWait/time.Second) {
			return "", errors.New("expires_in_seconds must be between 0 and 840")
		}
		if arg.ExpiresInSeconds == 0 {
			arg.ExpiresInSeconds = int(defaultTakeoverWait / time.Second)
		}
		in, err := normalizeQuestionInput(askQuestionInput{Question: arg.Question, Type: questionTakeover, SourceURL: arg.Site, ExpiresInSeconds: arg.ExpiresInSeconds})
		if err != nil {
			return "", err
		}
		if s.store.takeoverHandbacks(r.ID) >= maxTakeoverHandbacks {
			return "", tooloutcome.New(tooloutcome.Permanent, "takeover_limit", "not_executed", "The person already handed back this run's computer twice and the step is still blocked. Do not ask again; report what is still blocked so they can decide.", "explain_blocker").Err()
		}
		in.takeoverBinding = s.bindHandover(ctx, r, in.SourceURL)
		if in.takeoverBinding == "" {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			return "", tooloutcome.New(tooloutcome.Permanent, "handover_page_changed", "not_executed", "The focused browser page could not be verified for this site. No handover was opened. Reinspect the page and its site before requesting control again. If verification is unavailable, report the blocker.", "inspect_state").Err()
		}
		return s.postHandoverCard(ctx, c, r, in)
	}}
}

// handoverActionSnapshot marks the work-trace picture taken when a takeover is
// requested; the takeover card shows the newest one taken before it.
const handoverActionSnapshot = "handover.snapshot"

// A tab ID survives navigation. Bind the document and location as well, so
// a reload or an in-page route change invalidates the old request. Never
// persist a raw browser ID, URL path, fragment or query in a handover.
func (f runBrowserPreviewFrame) handoverBinding(runID, origin string) string {
	page, err := formSourceURL(f.URL)
	if err != nil || formOrigin(page) != origin || f.TargetID == "" || f.DocumentID == "" {
		return ""
	}
	key, _ := json.Marshal([]string{runID, origin, f.TargetID, f.DocumentID, f.URL, f.Fragment})
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:])
}

// Bind even when the trace is off or this site is private. Only the optional
// poster uses the viewer's image path, before the card exists and only if
// it still shows the exact document verified by the metadata request.
func (s *Server) bindHandover(ctx context.Context, r Run, origin string) string {
	if s.store == nil || r.ID == "" {
		return ""
	}
	lease := s.computerLease(r.BotID)
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if lockComputerLease(wait, lease) != nil {
		return ""
	}
	if !s.ownsComputer(r) {
		if !s.claimComputerOwner(r.BotID, r.ID) {
			lease.Unlock()
			return ""
		}
		defer s.releaseComputerOwner(r.BotID, r.ID)
	}
	frame, ok := s.browserPreviewLocked(ctx, r, true)
	lease.Unlock()
	if !ok || !s.ownsComputer(r) {
		return ""
	}
	current, err := s.store.GetRun(r.ID)
	if err != nil || current.BotID != r.BotID || current.Status != "running" || current.ConversationID != r.ConversationID {
		return ""
	}
	binding := frame.handoverBinding(r.ID, origin)
	if binding != "" && s.autoBool(autoWorkTrace) && s.traceRedaction(frame.URL, true) == "" {
		if shot, ok := s.runBrowserFrame(ctx, current); ok && shot.handoverBinding(r.ID, origin) == binding {
			out, _ := json.Marshal(map[string]string{"image_url": shot.ImageURL})
			s.recordTraceLabeled(ctx, r, "computer_browser", handoverActionSnapshot, "takeover", "", shot.URL, true, string(out), "background")
		}
	}
	return binding
}

func (s *Server) connectionTool(c Conversation, r Run) Tool {
	return Tool{Name: "request_connection", Description: "Ask the person to connect one configured OAuth service, right here in the chat, using the same sign-in flow Settings offers on their device. Name the service exactly as manage_extensions lists it and say in question why it is needed. The run suspends until the connection succeeds, fails, is declined, is cancelled or expires; waiting does not use active time and survives a service restart. The result is status connected, failed, declined, cancelled or expired. The service's credentials are never returned. A service that is already connected needs no card and returns already_connected. Do not repeat a request the person declined or that failed.", Parameters: objectSchema(map[string]any{
		"service":            map[string]any{"type": "string", "description": "Name of an existing MCP service that uses OAuth"},
		"question":           map[string]any{"type": "string", "description": "Why the service is needed, in one or two plain sentences"},
		"expires_in_seconds": questionExpirySchema(),
	}, []string{"service", "question"}), Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := requireHumanPresent(c); err != nil {
			return "", err
		}
		var arg struct {
			Service          string `json:"service"`
			Question         string `json:"question"`
			ExpiresInSeconds int    `json:"expires_in_seconds"`
		}
		if json.Unmarshal(raw, &arg) != nil {
			return "", ErrQuestionInvalidAnswer
		}
		arg.Service = strings.TrimSpace(arg.Service)
		oauth, connected, err := s.connectionState(arg.Service)
		if err != nil {
			return "", err
		}
		if !oauth {
			return "", tooloutcome.InvalidArguments(s.unknownConnectionMessage(arg.Service))
		}
		if connected {
			return `{"status":"already_connected","connected":true}`, nil
		}
		in, err := normalizeQuestionInput(askQuestionInput{Question: arg.Question, Type: questionConnection, Target: arg.Service, ExpiresInSeconds: arg.ExpiresInSeconds})
		if err != nil {
			return "", err
		}
		return s.postHandoverCard(ctx, c, r, in)
	}}
}

func (s *Server) postHandoverCard(ctx context.Context, c Conversation, r Run, in askQuestionInput) (string, error) {
	q, err := s.CreateQuestion(c.ID, r, in)
	if err != nil {
		return "", err
	}
	if _, err = s.store.Event(c.ID, "question", q.Card()); err != nil {
		_, _ = s.store.CancelQuestion(q.ID)
		return "", err
	}
	answer, err := s.WaitQuestion(ctx, q.ID)
	return string(answer), err
}

// connectionState reports whether name is a configured OAuth service and
// whether its credentials are currently present.
func (s *Server) connectionState(name string) (oauth, connected bool, err error) {
	if s.extensions == nil || name == "" {
		return false, false, nil
	}
	servers, err := s.extensions.ListMCP()
	if err != nil {
		return false, false, errors.New("extension configuration could not be read")
	}
	for _, server := range servers {
		if server.Name == name && server.OAuth != nil {
			return true, server.OAuth.Connected, nil
		}
	}
	return false, false, nil
}

// unknownConnectionMessage names the service asked for and lists the OAuth
// services request_connection accepts.
func (s *Server) unknownConnectionMessage(service string) string {
	msg := "service " + strconv.Quote(service) + " is not configured or does not use OAuth sign-in."
	if s.extensions == nil {
		return msg
	}
	servers, err := s.extensions.ListMCP()
	if err != nil {
		return msg
	}
	var names []string
	for _, server := range servers {
		if server.OAuth != nil {
			names = append(names, server.Name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return msg + " No configured service uses OAuth sign-in."
	}
	if len(names) > 20 {
		names = names[:20]
	}
	return msg + " Services that accept it: " + strings.Join(names, ", ") + "."
}

func (s *Server) connectionEstablished(name string) bool {
	oauth, connected, err := s.connectionState(name)
	return err == nil && oauth && connected
}

type handoverPage struct {
	runID, origin, binding string
	preparing              bool
}

// A pending question alone is insufficient. Only the exact input wait of
// the suspended run may grant or renew control, including after a restart.
// A card can be visible briefly before its checkpoint commits. During that
// interval return preparing=true, ok=false so the UI can offer a retry.
func (s *Server) pendingHandover(questionID, botID string) (handoverPage, bool) {
	var page handoverPage
	var expires string
	err := s.store.db.QueryRow(`SELECT q.run_id,q.source_url,COALESCE(q.handover_target,''),COALESCE(q.expires_at,''),r.status='running'
		FROM questions q JOIN runs r ON r.id=q.run_id AND r.bot_id=q.bot_id AND r.conversation_id=q.conversation_id
		LEFT JOIN run_input_waits w ON w.run_id=r.id AND w.question_id=q.id
		WHERE q.id=? AND q.bot_id=? AND q.type=? AND q.status=?
		AND (r.status='running' OR (r.status='waiting' AND w.state='waiting'))`,
		questionID, botID, questionTakeover, questionPending).Scan(&page.runID, &page.origin, &page.binding, &expires, &page.preparing)
	if err != nil {
		return handoverPage{}, false
	}
	if expires != "" {
		if t, e := time.Parse(time.RFC3339Nano, expires); e != nil || !time.Now().UTC().Before(t) {
			return handoverPage{}, false
		}
	}
	return page, !page.preparing
}

// endHandoverControl releases the person's hold on the desktop once their
// takeover card has ended, so the resumed run never queues behind it.
func (s *Server) endHandoverControl(q Question) bool {
	if q.Type != questionTakeover || q.ID == "" {
		return true
	}
	s.computerOwnerMu.Lock()
	c := s.computerControls[q.BotID]
	s.computerOwnerMu.Unlock()
	if c == nil || c.handover != q.ID {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return s.releaseControl(c)
}

// maxTakeoverHandbacks bounds how often one run asks the person to step in
// after they already handed back: a step still blocked after two rounds is
// reported, not asked a third time.
const maxTakeoverHandbacks = 2

// takeoverHandbacks counts the takeover cards of a run the person answered done.
func (s *Store) takeoverHandbacks(runID string) int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM questions WHERE run_id=? AND type=? AND status=? AND answer_json=?`, runID, questionTakeover, questionAnswered, `"`+takeoverDone+`"`).Scan(&n)
	return n
}

// holdsPendingTakeover says whether the run is parked on a takeover card; its
// browser tabs are the page the person is about to act on.
func (s *Store) holdsPendingTakeover(runID string) bool {
	var found bool
	_ = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM questions WHERE run_id=? AND type=? AND status=?)`, runID, questionTakeover, questionPending).Scan(&found)
	return found
}
