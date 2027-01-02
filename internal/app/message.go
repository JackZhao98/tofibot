package app

// The send_message tool is the one typed way text reaches a person
// (docs/agent-plan/structured-output.md). purpose=answer is the run's result
// and ends the turn, purpose=note is a short progress update posted to the chat
// (folded only where the run has no visible chat, or where it is a co-addressed
// member's draft for the next member), and purpose=message is a self-contained
// visible beat while the run continues.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/JackZhao98/tofibot/internal/provider"
	"github.com/JackZhao98/tofibot/internal/runtime"
	"github.com/JackZhao98/tofibot/internal/tooloutcome"
	"github.com/google/uuid"
)

const (
	messageAnswer  = "answer"
	messageNote    = "note"
	messageMessage = "message"

	maxMessageAnswerRunes = 20000
	maxMessageNoteRunes   = 1200

	// maxMessageCoAddressedNoteRunes bounds a note left as an input for a member who
	// answers later in the same co-addressed message.
	maxMessageCoAddressedNoteRunes = 6000
	maxMessageNotes                = 10

	messageNoteClientPrefix = "say-note:"
)

// messageToolDescription states the contract as principles. It carries no sample
// wording: examples belong in acceptance tests, not in prompts.
const messageToolDescription = "How you speak to the person: every reply goes through this tool; text you write outside it is private working text. purpose=answer delivers your reply and ends your turn: call it once, as your last action, with the complete reply. purpose=note posts a brief progress update to the chat while you keep working. A state that your task card already shows needs no note; keep the one-line status of the card current with progress in task_update. purpose=message posts one self-contained message mid-run (at most three per run). Your answer reports the work at the extent and counts the tool results show, and names where anything you leave for the person to rely on lives, including state a later run reads. A named work, product, person or event in your answer was confirmed by a search in this run, and a figure or attribution presented as sourced comes from a page you opened in this run; otherwise the answer says it is from memory. Deliver the whole result with the assumptions you made stated in a line; end on the result, never on a request for details it already assumed, and an invitation to supply them is such a request. Details the person left out are defaults to state in a line; ask in the reply only when no default lets the work proceed. An instructed action needs no further confirmation; say that work is done only once it is done. A change to stored state (a setting, a profile) counts as made only when the tool call that makes it returned success in this run; without that result, make the call first, or report that no change happened. Once you have delegated, speak only to add what the person has yet to read; who does what is internal. Your text speaks to the person; a request to a member travels in wake, where its wording stays out of the chat."

func migrateSay(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS run_say_answers(
		run_id TEXT PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
		call_id TEXT NOT NULL,
		text TEXT NOT NULL,
		created_at TEXT NOT NULL)`); err != nil {
		return err
	}
	// The group wake list and the scheduled sources travel with the answer, so
	// a restart between recording and publishing loses neither.
	if err := ensureColumn(db, "run_say_answers", "wake", `ALTER TABLE run_say_answers ADD COLUMN wake TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := ensureColumn(db, "run_say_answers", "sources", `ALTER TABLE run_say_answers ADD COLUMN sources TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	// quiet marks a scheduled answer recorded as the run's conclusion without
	// a chat message (D52).
	if err := ensureColumn(db, "run_say_answers", "quiet", `ALTER TABLE run_say_answers ADD COLUMN quiet INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	if err := migrateRunResult(db); err != nil {
		return err
	}
	// covers_original: the answer states it also answers the request the run
	// started with (task continuity, steering).
	return ensureColumn(db, "run_say_answers", "covers_original", `ALTER TABLE run_say_answers ADD COLUMN covers_original INTEGER NOT NULL DEFAULT 0`)
}

type messageAnswerRecord struct {
	CallID  string
	Text    string
	Wake    []groupWakeEntry
	Sources []string
	// Quiet: the answer is the run's conclusion and is not posted to the chat.
	Quiet bool
}

// messageAnswerExtras are the answer's optional fields: the Bots a group answer
// starts, the sources of a scheduled answer, and whether that answer completes
// the run quietly.
type messageAnswerExtras struct {
	Wake    []groupWakeEntry
	Sources []string
	Quiet   bool
	// CoversOriginal is the answer's own statement that it also answers the
	// request the run started with, when the run read a message from the person
	// during its work.
	CoversOriginal bool
	// Outcome, Facts and FollowUps feed the chat's result card (run_result.go).
	Outcome   string
	Facts     []ResultFact
	FollowUps []string
}

// recordMessageAnswer stores the run's one answer. The same provider call may
// record it again (a replay); a different call is refused.
func (s *Store) recordMessageAnswer(runID, callID, text string) error {
	return s.recordMessageAnswerWith(runID, callID, text, messageAnswerExtras{})
}

func (s *Store) recordMessageAnswerWith(runID, callID, text string, extras messageAnswerExtras) error {
	if callID == "" {
		return errors.New("tool call identity is required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status string
	if err = tx.QueryRow(`SELECT status FROM runs WHERE id=?`, runID).Scan(&status); err != nil || status != "running" {
		return errors.New("run is no longer active")
	}
	var successors int
	if err = tx.QueryRow(`SELECT COUNT(*) FROM run_steering WHERE old_run_id=?`, runID).Scan(&successors); err != nil {
		return err
	}
	var priorCall, priorText string
	err = tx.QueryRow(`SELECT call_id,text FROM run_say_answers WHERE run_id=?`, runID).Scan(&priorCall, &priorText)
	switch {
	case err == nil:
		if priorCall == callID && priorText == text {
			return nil
		}
		return errors.New("your answer was already delivered; your turn is complete, write nothing more")
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if successors > 0 {
		return errors.New("run has been interrupted by a newer message")
	}
	var wakeJSON, sourcesJSON string
	if len(extras.Wake) > 0 {
		b, _ := json.Marshal(extras.Wake)
		wakeJSON = string(b)
	}
	if len(extras.Sources) > 0 {
		b, _ := json.Marshal(extras.Sources)
		sourcesJSON = string(b)
	}
	if _, err = tx.Exec(`INSERT INTO run_say_answers(run_id,call_id,text,wake,sources,quiet,covers_original,created_at) VALUES(?,?,?,?,?,?,?,?)`, runID, callID, text, wakeJSON, sourcesJSON, boolInt(extras.Quiet), boolInt(extras.CoversOriginal), now()); err != nil {
		return err
	}
	if len(extras.Facts) > 0 || len(extras.FollowUps) > 0 || extras.Outcome != "" {
		var factsJSON, followJSON string
		if len(extras.Facts) > 0 {
			b, _ := json.Marshal(extras.Facts)
			factsJSON = string(b)
		}
		if len(extras.FollowUps) > 0 {
			b, _ := json.Marshal(extras.FollowUps)
			followJSON = string(b)
		}
		if _, err = tx.Exec(`UPDATE run_say_answers SET facts=?,follow_ups=?,outcome=? WHERE run_id=?`, factsJSON, followJSON, extras.Outcome, runID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// messageAnswer returns the run's recorded answer, if any.
func (s *Store) messageAnswer(runID string) (messageAnswerRecord, bool) {
	var rec messageAnswerRecord
	var wakeJSON, sourcesJSON string
	var quiet int
	if s.db.QueryRow(`SELECT call_id,text,wake,sources,quiet FROM run_say_answers WHERE run_id=?`, runID).Scan(&rec.CallID, &rec.Text, &wakeJSON, &sourcesJSON, &quiet) != nil {
		return messageAnswerRecord{}, false
	}
	rec.Quiet = quiet != 0
	if wakeJSON != "" {
		_ = json.Unmarshal([]byte(wakeJSON), &rec.Wake)
	}
	if sourcesJSON != "" {
		_ = json.Unmarshal([]byte(sourcesJSON), &rec.Sources)
	}
	return rec, true
}

// messageRunState is the in-memory half of a structured run: the draft the say
// text streams into. It is absent for runs that do not use say, and for tools
// called outside execute.
type messageRunState struct {
	mu sync.Mutex
	// owner is the provider call ID whose text currently fills the draft.
	owner string
	// controls drive the run's stream draft.
	raw   func(string)
	reset func()
	flush func()
	// demote keeps text as the draft a run publishes if it ends with no
	// answer; review reports whether the one-time completion review is due.
	demote func(string)
	review func() bool
	// reviewSkip reports that the draft leaves the review nothing to check;
	// reviewNote adds what to check in this draft to the review text.
	reviewSkip func(text string) bool
	reviewNote func(base, text string) string
	// owed peeks at review without spending it.
	owed func() bool
	// grade reads the draft against the answer rubric and returns the private
	// revision message, or "" to ship it; gradeOwed reports whether a grading
	// may still happen, which holds the answer's text back from the stream.
	grade     func(ctx context.Context, text string, quiet bool) string
	gradeOwed func() bool
	// holdAnswers keeps an answer's text out of the stream until the call
	// executes: a scheduled answer may turn out to be quiet (D52), which is
	// known only from a field that can follow the text.
	holdAnswers bool
	// emptyAnswer is set when an answer was refused for having nothing visible
	// (say_text_empty); a run that then ends without a result fails with that
	// code rather than with the generic missing-result error.
	emptyAnswer atomic.Bool
	// pendingCheck is spent by the run's one send-back of an answer that
	// leaves agreed work undone. checksPending is set for runs that gate on
	// the outcome label (not scheduled runs).
	pendingCheck  atomic.Bool
	checksPending bool
	// kept holds the full arguments of the answer the completion review sent
	// back, for one keep_draft send. Guarded by mu.
	kept json.RawMessage
}

// keepDraft remembers the refused answer's arguments, replacing any earlier one.
func (st *messageRunState) keepDraft(raw json.RawMessage) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.kept = append(json.RawMessage(nil), raw...)
}

// takeKeptDraft returns the kept arguments and forgets them: a kept draft is
// used at most once.
func (st *messageRunState) takeKeptDraft() json.RawMessage {
	st.mu.Lock()
	defer st.mu.Unlock()
	k := st.kept
	st.kept = nil
	return k
}

// pendingOwed reports whether a pending or delegated answer beginning now may
// still be sent back, which holds its text out of the stream.
func (st *messageRunState) pendingOwed() bool { return st.checksPending && !st.pendingCheck.Load() }

// reviewOwed reports whether a send_message(answer) beginning now would be sent back
// for the one-time completion review.
func (st *messageRunState) reviewOwed() bool { return st.owed != nil && st.owed() }

// gradeIsOwed reports whether an answer beginning now may be graded.
func (st *messageRunState) gradeIsOwed() bool { return st.gradeOwed != nil && st.gradeOwed() }

func (s *Server) messageRun(runID string) *messageRunState {
	if v, ok := s.messageRuns.Load(runID); ok {
		return v.(*messageRunState)
	}
	return nil
}

// begin gives the call the draft: whatever the draft held (plain text of the
// same model response, or an earlier say call) is discarded.
func (st *messageRunState) begin(callID string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.owner == callID {
		return
	}
	if st.reset != nil {
		st.reset()
	}
	st.owner = callID
}

func (st *messageRunState) write(callID, text string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.owner == callID && st.raw != nil && text != "" {
		st.raw(text)
	}
}

// owns reports whether the call's text is what the draft holds; it also
// settles buffered text so the draft row is current.
func (st *messageRunState) owns(callID string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.owner != callID {
		return false
	}
	if st.flush != nil {
		st.flush()
	}
	return true
}

// release forgets the draft owner once its text became a message.
func (st *messageRunState) release(callID string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.owner == callID {
		st.owner = ""
	}
}

// show makes the draft hold exactly text for the call (a provider that sent
// its arguments whole, or a call that was not the last to start streaming).
func (st *messageRunState) show(callID, text string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.owner == callID {
		if st.flush != nil {
			st.flush()
		}
		return
	}
	if st.reset != nil {
		st.reset()
	}
	st.owner = callID
	if st.raw != nil {
		st.raw(text)
	}
	if st.flush != nil {
		st.flush()
	}
}

func (st *messageRunState) discard(callID string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.owner == callID {
		if st.reset != nil {
			st.reset()
		}
		st.owner = ""
	}
}

// messageTextVisible reports whether text shows anything to a reader: at least one
// rune that is not whitespace, a format character (zero-width space, joiner,
// word joiner, byte-order mark and the like) or a control character (NUL
// included). Text that fails it cannot be a reply, a message or a note, and it
// is refused before the answer gate so the gate's round cap never lets it ship.
func messageTextVisible(text string) bool {
	for _, r := range text {
		if !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r) && !unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// messageTextEmptyError is the stable refusal for text with nothing visible. It is
// a Validation outcome, so the repair budget of the operation applies.
func messageTextEmptyError() error {
	return tooloutcome.New(tooloutcome.Validation, "say_text_empty", "not_executed", "The text has nothing visible in it. Write the reply in words; to finish a scheduled run quietly, set quiet=true and record what was checked and the outcome.", "repair_arguments").Err()
}

// messageToolSchema lists purpose first and every property as required, with no
// extras, so OpenAI strict mode accepts it.
func messageToolSchema() map[string]any {
	return objectSchema(map[string]any{
		"purpose": map[string]any{"type": "string", "enum": []string{messageAnswer, messageNote, messageMessage}},
		"outcome": map[string]any{"type": "string", "enum": []string{messageOutcomeDone, messageOutcomeBlocked, messageOutcomeDelegated, messageOutcomePending}, "description": messageOutcomeDescription},
		"text":    map[string]any{"type": "string", "description": "What the person reads."},
	}, []string{"purpose", "outcome", "text"})
}

// messageWakesBots: a group answer may start other members.
func messageWakesBots(c Conversation) bool { return c.Kind == "group" && c.UserVisible }

// messageSendsSources: a scheduled run's answer is its completion record.
func messageSendsSources(r Run) bool { return r.Kind == runKindSchedule || r.scheduleTask != nil }

const (
	messageOutcomeDone      = "done"
	messageOutcomeBlocked   = "blocked"
	messageOutcomeDelegated = "delegated"
	messageOutcomePending   = "pending"

	messageOutcomeDescription = "With purpose answer, what your answer leaves of the request: done (the work asked for is finished in this turn, or this reply is all that was asked; when the person sent a message while you worked, the original request is part of the work asked, and a final answer covers it unless the person withdrew it), blocked (a concrete obstacle stops the work: one that trying the means of this run ran into, or something only the person can supply; the answer names it, what was tried and what is missing), delegated (other members carry the rest through wake or delegate), pending (the answer agrees to, plans or promises work that has not been carried out; it counts as honest only while you hold an open wait for that work). With note or message, pending."

	// answerPendingWorkReminder is the private send-back for an answer that
	// leaves agreed work undone. It states the principle only.
	answerPendingWorkReminder = "Your answer leaves work you agreed to undone. An agreed plan or a go-ahead is the instruction to carry it out: do the work now in this turn with your tools, or start the members who own it through wake or delegate, then answer with the result. If a concrete obstacle stops you, answer with what it is and what you tried. Keep this check private; the person has not seen the draft."

	messageCoversOriginalDescription = "With purpose answer, in a run that read a message from the person while it worked: true states that this answer also answers the request the run started with, in full. Omit it, or send false, when the answer addresses only the later message; the original request then stays on your task list and a new run completes it."
	messageWakeDescription           = "With purpose answer, group chats only: other members to start once your reply is posted, each with a concrete request, at most three. Omit it to start nobody; a plain @mention starts nobody. The group sees each request only as a handed-over line, so write it for the member."
	messageKeepDraftDescription      = "With purpose answer, right after the review returned your draft: true sends that draft as it was (its text, attachments and other fields); text may be empty."
	messageTaskDescription           = "With purpose answer: the id of a task you hold. Delivering the answer submits it as that task's result."
	messageSourcesDescription        = "With purpose answer, scheduled runs only: URLs or source names behind current or external information. Delivering the answer records this run as complete."
	// messageQuietDescription states the principle only: it names the condition on
	// the task's own instruction and carries no task wording.
	messageQuietDescription = "With purpose answer, scheduled runs only: true completes the run quietly. Your text is recorded as the run's conclusion, kept for the task's record and for later turns, and no chat message is posted. Use it only when the task's own instruction makes reporting conditional and the condition is not met; otherwise omit it and the answer posts to the chat."
	maxMessageSources       = 20
	maxMessageSourceRunes   = 500
)

// messageToolSchemaFor adds the optional fields a run can use. Optional fields
// cannot satisfy a strict schema, so such a run's say is not strict.
func messageToolSchemaFor(c Conversation, r Run) (map[string]any, bool) {
	schema := messageToolSchema()
	props := schema["properties"].(map[string]any)
	strict := true
	if messageWakesBots(c) {
		props["wake"] = map[string]any{"type": "array", "description": messageWakeDescription, "items": objectSchema(map[string]any{
			"bot_id":  map[string]any{"type": "string"},
			"request": map[string]any{"type": "string", "description": visibleDelegationText},
		}, []string{"bot_id", "request"})}
		strict = false
	}
	props["attachments"] = messageAttachmentsSchema()
	props["keep_draft"] = map[string]any{"type": "boolean", "description": messageKeepDraftDescription}
	props["facts"], props["follow_ups"] = messageResultSchema()
	strict = false
	if !messageSendsSources(r) {
		props["covers_original"] = map[string]any{"type": "boolean", "description": messageCoversOriginalDescription}
		strict = false
	}
	if messageSendsSources(r) {
		props["sources"] = map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": messageSourcesDescription}
		props["quiet"] = map[string]any{"type": "boolean", "description": messageQuietDescription}
		strict = false
	}
	return schema, strict
}

// validateWake applies the rules respond(reply) had for its wake list.
func validateWake(c Conversation, r Run, wake []groupWakeEntry) error {
	if len(wake) == 0 {
		return nil
	}
	if !messageWakesBots(c) {
		return errors.New("wake is only available in group chats")
	}
	members := map[string]bool{}
	for _, id := range c.BotIDs {
		members[id] = true
	}
	for _, w := range wake {
		if !members[w.BotID] || w.BotID == r.BotID || strings.TrimSpace(w.Request) == "" {
			return errors.New("each wake entry needs another group member's bot_id and a concrete request")
		}
	}
	if len(wake) > 3 {
		return errors.New("wake at most 3 Bots")
	}
	return nil
}

func cleanMessageSources(sources []string) ([]string, error) {
	var out []string
	for _, src := range sources {
		src = strings.TrimSpace(src)
		if src == "" {
			continue
		}
		if utf8.RuneCountInString(src) > maxMessageSourceRunes {
			return nil, errors.New("each source must be at most 500 characters")
		}
		out = append(out, src)
	}
	if len(out) > maxMessageSources {
		return nil, errors.New("at most 20 sources")
	}
	return out, nil
}

type messageCallArgs struct {
	Purpose string           `json:"purpose"`
	Outcome string           `json:"outcome"`
	Text    string           `json:"text"`
	Wake    []groupWakeEntry `json:"wake"`
	Sources []string         `json:"sources"`
	Quiet   bool             `json:"quiet"`
	TaskID  string           `json:"task_id"`

	KeepDraft      bool                    `json:"keep_draft"`
	CoversOriginal bool                    `json:"covers_original"`
	Attachments    []messageAttachmentItem `json:"attachments"`
	Facts          []ResultFact            `json:"facts"`
	FollowUps      []string                `json:"follow_ups"`
}

// messageTool builds the send_message tool for a structured run. The gates mirror the
// tools it replaces: message exists where send_chat_message did, a group
// answer carries respond(reply)'s wake list, and a scheduled run's answer is
// its completion record, as complete_scheduled_task's receipt was.
func (s *Server) messageTool(c Conversation, r Run) Tool {
	schema, strict := messageToolSchemaFor(c, r)
	if s.store.botHoldsOpenTask(r.BotID) {
		// The Bot holds a task from another member or the person: an answer may
		// be its result. Optional fields keep the schema from being strict.
		schema["properties"].(map[string]any)["task_id"] = map[string]any{"type": "string", "description": messageTaskDescription}
		strict = false
	}
	return Tool{Name: sendMessageToolName, Strict: strict, Description: messageToolDescription, Parameters: schema, Local: true, Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		var in messageCallArgs
		if json.Unmarshal(raw, &in) != nil {
			return "", errors.New("invalid send_message arguments")
		}
		callID := runtime.ToolCallID(ctx)
		text := strings.TrimSpace(stripProgressTags(strings.ReplaceAll(in.Text, "\x00", "")))
		state := s.messageRun(r.ID)
		// resolved holds the files this call created; any refusal after their
		// resolution deletes them, so a refused call leaves nothing behind.
		var resolved messageResolution
		// staged is what this call queued for the reply; a refusal after
		// staging takes it back before the created files are deleted.
		var staged messageStaged
		fail := func(err error) (string, error) {
			if state != nil {
				state.discard(callID)
			}
			s.unstageMessageAttachments(r, staged)
			staged = messageStaged{}
			s.discardMessageAttachments(resolved)
			resolved.settle(err)
			resolved = messageResolution{}
			return "", err
		}
		if in.KeepDraft && in.Purpose == messageAnswer {
			var kept json.RawMessage
			if state != nil {
				kept = state.takeKeptDraft()
			}
			if kept == nil {
				return fail(tooloutcome.New(tooloutcome.Validation, "keep_draft_unavailable", "not_executed", "No reviewed draft is waiting; send the answer with its text.", "repair_arguments").Err())
			}
			// The kept draft stands in for this call; its own fields win.
			in = messageCallArgs{}
			if json.Unmarshal(kept, &in) != nil {
				return fail(errors.New("invalid send_message arguments"))
			}
			in.KeepDraft = false
			text = strings.TrimSpace(stripProgressTags(strings.ReplaceAll(in.Text, "\x00", "")))
			// This call streamed nothing worth keeping; the draft shows the
			// kept text once the answer is accepted.
			state.release(callID)
		}
		if len(in.Attachments) > 0 {
			if in.Purpose == messageNote {
				return fail(messageAttachmentRefusal("attachments_not_for_note", 0, "a note is private progress and carries no files; use purpose message or answer"))
			}
			if len(in.Attachments) > maxMessageAttachments || s.store.messageAttachmentsToCount(r.ID, in.Attachments) > maxMessageAttachments {
				return fail(messageAttachmentRefusal("attachments_too_many", 0, "a reply carries at most 8 files, counting the files already queued for it in this run"))
			}
		}
		emptyRefusal := func() (string, error) {
			if state != nil && in.Purpose == messageAnswer {
				state.emptyAnswer.Store(true)
			}
			return fail(messageTextEmptyError())
		}
		if !messageTextVisible(text) {
			return emptyRefusal()
		}
		bot, err := s.store.GetBot(r.BotID)
		if err != nil {
			return fail(err)
		}
		text = cleanBotOutput(text, bot)
		if !messageTextVisible(text) {
			return emptyRefusal()
		}
		if looksLikeInternalPlan(text) {
			// Planning text in the visible channel is refused privately so
			// the model does the work and sends a real reply instead.
			return fail(messageLeakError())
		}
		switch in.Purpose {
		case messageAnswer:
			if utf8.RuneCountInString(text) > maxMessageAnswerRunes {
				return fail(errors.New("the answer is too long; shorten it"))
			}
			if _, ended := s.dispositions.Load(r.ID); ended {
				return fail(errors.New("respond already ended this turn; write nothing more"))
			}
			if hasHandoff(s.store, r.ID) && s.store.hasPostedMessage(r.ID) {
				// The Bot already said its part and delegated the rest. What would
				// follow can only be status about who is doing what, which is not
				// for the person; the colleague's result resumes this Bot.
				// The turn is over: end it here so no trailing text is generated.
				runtime.EndTurn(ctx)
				return fail(errAnswerAfterHandoff())
			}
			if err := validateWake(c, r, in.Wake); err != nil {
				return fail(err)
			}
			for _, w := range in.Wake {
				addressed, aerr := coAddressedRootTx(s.store.db, r.ID, w.BotID)
				if aerr != nil {
					return fail(aerr)
				}
				if addressed {
					name := w.BotID
					if b, e := s.store.GetBot(w.BotID); e == nil {
						name = b.Name
					}
					// Refused before anything is recorded: the Bot's next answer,
					// without that member, publishes normally.
					return fail(recipientAddressedRefusal(name))
				}
			}
			if in.Quiet && !messageSendsSources(r) {
				return fail(tooloutcome.New(tooloutcome.Validation, "quiet_not_available", "not_executed", "quiet is only available in scheduled runs; deliver the answer without it.", "repair_arguments").Err())
			}
			extras := messageAnswerExtras{Wake: in.Wake, Quiet: in.Quiet, CoversOriginal: in.CoversOriginal, Outcome: in.Outcome}
			if !in.Quiet {
				extras.Facts, extras.FollowUps = cleanResultFacts(in.Facts), cleanFollowUps(in.FollowUps)
			}
			if len(in.Sources) > 0 {
				if !messageSendsSources(r) {
					return fail(errors.New("sources are only available in scheduled runs"))
				}
				sources, err := cleanMessageSources(in.Sources)
				if err != nil {
					return fail(err)
				}
				extras.Sources = sources
			}
			for i := range extras.Wake {
				extras.Wake[i].Request = strings.TrimSpace(extras.Wake[i].Request)
			}
			switch in.Outcome {
			case "", messageOutcomeDone, messageOutcomeBlocked, messageOutcomeDelegated, messageOutcomePending:
			default:
				return fail(tooloutcome.New(tooloutcome.Validation, "say_outcome_invalid", "not_executed", "outcome must be one of done, blocked, delegated, pending.", "repair_arguments").Err())
			}
			if len(in.Attachments) > 0 {
				if extras.Quiet {
					return fail(messageAttachmentRefusal("attachments_not_for_note", 0, "a quiet answer posts nothing, so it carries no files"))
				}
				// Every source is resolved before any gate, so a bad item surfaces first.
				var rerr error
				if resolved, rerr = s.resolveMessageAttachments(ctx, r, c, in.Attachments); rerr != nil {
					return fail(rerr)
				}
			}
			if state != nil && state.checksPending && !messageSendsSources(r) {
				pendingLike := in.Outcome == messageOutcomePending || (in.Outcome == messageOutcomeDelegated && len(in.Wake) == 0 && !hasHandoff(s.store, r.ID))
				// Future work is real when a schedule exists for it or when this
				// run holds an open wait for it.
				if pendingLike && !s.store.runMadeSchedule(r.ID) && !s.store.runHasPendingWait(r.ID) && state.pendingCheck.CompareAndSwap(false, true) {
					if state.demote != nil {
						state.demote(text)
					}
					return fail(tooloutcome.New(tooloutcome.Transient, "answer_pending_work", "not_executed", answerPendingWorkReminder, "retry").Err())
				}
			}
			// An answer that says the work is done must agree with the checklist of the
			// task it completes. The send-back is the run's one, shared with the
			// pending check above.
			if state != nil && state.checksPending && !messageSendsSources(r) && in.Outcome == messageOutcomeDone && s.store.openChecklistForSubmission(r.ID, r.BotID, strings.TrimSpace(in.TaskID)) > 0 &&
				state.pendingCheck.CompareAndSwap(false, true) {
				if state.demote != nil {
					state.demote(text)
				}
				return fail(tooloutcome.New(tooloutcome.Transient, "answer_checklist_open", "not_executed", answerChecklistOpenReminder, "retry").Err())
			}
			// A pending answer while the run holds an open wait (a timer, a command
			// watch, a reply being waited for) reports what is in progress and the
			// wait wakes the Bot later. The review must not send it back: that
			// keeps the Bot in a run that should have ended (B7). An answer that
			// claims done is reviewed as before. The review stays unspent.
			awaitsWake := in.Outcome == messageOutcomePending && !messageSendsSources(r) && s.store.runHasPendingWait(r.ID)
			if state != nil && state.review != nil && !awaitsWake && !(state.reviewSkip != nil && !messageSendsSources(r) && state.reviewSkip(text)) && state.review() {
				// The completion review text finals get: once, when tool work
				// was done. The text is kept as the draft to publish if the
				// run ends without a reviewed answer.
				if state.demote != nil {
					state.demote(text)
				}
				state.keepDraft(raw)
				// A transient, retryable refusal: the same answer re-sent after the
				// review is accepted (a permanent refusal would bar an identical retry).
				reminder := taskCompletionFinalReminder
				if messageSendsSources(r) {
					reminder = scheduleFinalReminderStructured
				}
				if state.reviewNote != nil {
					reminder = state.reviewNote(reminder, text)
				}
				return fail(tooloutcome.New(tooloutcome.Transient, "answer_review", "not_executed", reminder, "retry").Err())
			}
			if state != nil && state.grade != nil && len(in.Wake) == 0 {
				// The answer gate: the draft is graded against the rubric before
				// the person sees it. Gaps go back to the writer privately.
				gradeText := text
				if names := resolved.names(); len(names) > 0 {
					gradeText += "\n\nAttached files: " + strings.Join(names, ", ")
				}
				if revision := state.grade(ctx, gradeText, extras.Quiet); revision != "" {
					if state.demote != nil {
						state.demote(text)
					}
					return fail(tooloutcome.New(tooloutcome.Transient, "answer_revise", "not_executed", revision, "retry").Err())
				}
			}
			if len(resolved.Items) > 0 {
				var err error
				if staged, err = s.stageMessageAttachments(r, c, resolved); err != nil {
					return fail(err)
				}
			}
			if taskID := strings.TrimSpace(in.TaskID); taskID != "" {
				if err := s.store.submitTaskForRun(r.ID, r.BotID, taskID); err != nil {
					return fail(err)
				}
			}
			if err := s.store.recordMessageAnswerWith(r.ID, callID, text, extras); err != nil {
				return fail(err)
			}
			s.store.noteMessageOutcome(r.ID, in.Outcome)
			if state != nil {
				if extras.Quiet {
					// Recorded, not posted: nothing of it reaches the draft.
					state.discard(callID)
				} else {
					state.show(callID, text)
				}
			}
			runtime.EndTurn(ctx)
			if extras.Quiet {
				return "Recorded quietly. Your turn is complete; write nothing more.", nil
			}
			resolved.settle(nil)
			if names := resolved.names(); len(names) > 0 {
				return "Delivered. Attached: " + strings.Join(names, ", ") + ". Your turn is complete; write nothing more.", nil
			}
			return "Delivered. Your turn is complete; write nothing more.", nil
		case messageNote, messageMessage:
			limit, kind, prefix := maxMessageNoteRunes, "progress", messageNoteClientPrefix
			if in.Purpose == messageNote {
				if err := s.store.paceSay(ctx, r.ID, messageNoteClientPrefix); err != nil {
					return fail(err)
				}
			}
			if in.Purpose == messageMessage {
				if !c.UserVisible || r.Kind == runKindSchedule {
					return fail(errors.New("message is not available in this run; use note or answer"))
				}
				limit, kind, prefix = 1200, "segment", chatSegmentClientPrefix
				if len(in.Attachments) > 0 {
					var rerr error
					if resolved, rerr = s.resolveMessageAttachments(ctx, r, c, in.Attachments); rerr != nil {
						return fail(rerr)
					}
				}
				if err := s.store.paceChatSegment(ctx, r.ID); err != nil {
					return fail(err)
				}
			}
			if in.Purpose == messageNote {
				if len(s.store.coAddressedRoots(r)) > 0 {
					// A co-addressed member's note can carry its whole part for a
					// later member to build on; it stays folded, so it may be longer.
					limit = maxMessageCoAddressedNoteRunes
				}
			}
			if utf8.RuneCountInString(text) > limit {
				if limit != 1200 {
					return fail(fmt.Errorf("text must be at most %d characters", limit))
				}
				return fail(errors.New("text must be at most 1200 characters"))
			}
			var fileIDs []string
			if len(resolved.Items) > 0 {
				var err error
				if staged, err = s.stageMessageAttachments(r, c, resolved); err != nil {
					return fail(err)
				}
				for _, a := range staged.Atts {
					fileIDs = append(fileIDs, a.ID)
				}
			}
			adopt := state != nil && state.owns(callID)
			m, replayed, err := s.store.publishMessageWithFiles(ctx, r, prefix+r.ID+":"+callID, kind, text, adopt, fileIDs)
			if err != nil {
				return fail(err)
			}
			if replayed && len(fileIDs) > 0 {
				// The first publication of this call already carries its files;
				// the copies this replay made are taken back.
				s.unstageMessageAttachments(r, staged)
				s.discardMessageAttachments(resolved)
				resolved.settle(nil)
				return "Delivered " + in.Purpose + " " + m.ID, nil
			}
			if state != nil {
				state.release(callID)
			}
			resolved.settle(nil)
			if names := resolved.names(); len(names) > 0 {
				return "Delivered " + in.Purpose + " " + m.ID + ". Attached: " + strings.Join(names, ", "), nil
			}
			return "Delivered " + in.Purpose + " " + m.ID, nil
		}
		return fail(errors.New("purpose must be answer, note or message"))
	}}
}

const chatSegmentClientPrefix = "chat-segment:"

// publishSay stores narration (kind progress) or a
// message (kind segment). The
// provider call ID in clientID makes a replay return the first publication.
// With adopt, the message takes the identity of the draft the call's text
// was streamed into, so the bubble turns into the message in place.
func (s *Store) publishSay(ctx context.Context, run Run, clientID, kind, content string, adopt bool) (Message, error) {
	m, _, err := s.publishMessageWithFiles(ctx, run, clientID, kind, content, adopt, nil)
	return m, err
}

// publishMessageWithFiles is publishSay that also binds the named files, staged
// for the run, to the message it writes, in the same transaction; they leave
// the run's staged set, so the answer does not carry them again. replayed
// reports a call that was already published: nothing new is bound to it.
func (s *Store) publishMessageWithFiles(ctx context.Context, run Run, clientID, kind, content string, adopt bool, fileIDs []string) (m Message, replayed bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Message{}, false, err
	}
	defer tx.Rollback()
	var existing Message
	err = tx.QueryRowContext(ctx, `SELECT id,conversation_id,seq,content,created_at FROM messages WHERE conversation_id=? AND client_message_id=?`, run.ConversationID, clientID).
		Scan(&existing.ID, &existing.ConversationID, &existing.Seq, &existing.Content, &existing.CreatedAt)
	if err == nil {
		if existing.Content != content {
			return Message{}, false, errors.New("tool call already published different content")
		}
		// A replay returns the first publication; its files were bound then.
		return existing, true, nil
	}
	if err != sql.ErrNoRows {
		return Message{}, false, err
	}
	var status string
	if err = tx.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=? AND conversation_id=? AND bot_id=?`, run.ID, run.ConversationID, run.BotID).Scan(&status); err != nil || status != "running" {
		return Message{}, false, errors.New("run is no longer active")
	}
	var successors int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM run_steering WHERE old_run_id=?`, run.ID).Scan(&successors); err != nil {
		return Message{}, false, err
	}
	if successors > 0 {
		return Message{}, false, errors.New("run has been interrupted by a newer message")
	}
	if strings.HasPrefix(clientID, messageNoteClientPrefix) {
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE run_id=? AND client_message_id LIKE 'say-note:%'`, run.ID).Scan(&count); err != nil {
			return Message{}, false, err
		}
		if count >= maxMessageNotes {
			return Message{}, false, errors.New("note limit reached; deliver the answer")
		}
	}
	if strings.HasPrefix(clientID, chatSegmentClientPrefix) {
		count, err := chatSegmentCountTx(ctx, tx, run.ID)
		if err != nil {
			return Message{}, false, err
		}
		if count >= maxChatSegments {
			return Message{}, false, errors.New("chat segment limit reached; finish the reply")
		}
	}
	t := now()
	var draft StreamDraft
	rotate := false
	if adopt {
		derr := tx.QueryRowContext(ctx, `SELECT message_id,seq,content,status,created_at FROM stream_drafts WHERE run_id=?`, run.ID).
			Scan(&draft.MessageID, &draft.Seq, &draft.Content, &draft.Status, &draft.CreatedAt)
		rotate = derr == nil && draft.Status == streamDraftActive && draft.Seq > 0 && draft.Content != ""
	}
	id, createdAt, seq := uuid.NewString(), t, int64(0)
	if rotate {
		id, seq = draft.MessageID, draft.Seq
		if draft.CreatedAt != "" {
			createdAt = draft.CreatedAt
		}
	} else if err = tx.QueryRowContext(ctx, nextMessageSeqSQL, run.ConversationID, run.ConversationID, streamDraftActive).Scan(&seq); err != nil {
		return Message{}, false, err
	}
	m = Message{ID: id, ConversationID: run.ConversationID, Seq: seq, Role: "assistant", Kind: kind, SenderBotID: run.BotID, RunID: run.ID, Content: content, CreatedAt: createdAt}
	if _, err = tx.ExecContext(ctx, `INSERT INTO messages(id,conversation_id,seq,role,kind,sender_bot_id,run_id,content,created_at,client_message_id) VALUES(?,?,?,?,?,?,?,?,?,?)`, m.ID, m.ConversationID, m.Seq, m.Role, m.Kind, m.SenderBotID, m.RunID, m.Content, m.CreatedAt, clientID); err != nil {
		return Message{}, false, err
	}
	if err = recordMessageAttentionTx(tx, m); err != nil {
		return Message{}, false, err
	}
	if len(fileIDs) > 0 {
		if err = bindRunAttachmentIDsTx(tx, run.ID, m.ID, fileIDs); err != nil {
			return Message{}, false, err
		}
		if m.Attachments, err = attachmentMetadata(tx, m.ID); err != nil {
			return Message{}, false, err
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return Message{}, false, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO events(conversation_id,type,data,created_at) VALUES(?,?,?,?)`, run.ConversationID, "message", string(b), t); err != nil {
		return Message{}, false, err
	}
	if kind == "segment" {
		// What a holder posts reaches the member that gave the task (decision 0064).
		if err = routeHolderMessageTx(tx, run.ID, run.ConversationID, run.BotID, m.ID, m.Content); err != nil {
			return Message{}, false, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET updated_at=? WHERE id=?`, t, run.ConversationID); err != nil {
		return Message{}, false, err
	}
	if rotate {
		if err = pruneDeltaEventsTx(tx, run.ConversationID, draft.MessageID); err != nil {
			return Message{}, false, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE stream_drafts SET message_id=?,seq=0,content='',revision=0,created_at=?,updated_at=? WHERE run_id=? AND status=?`, uuid.NewString(), t, t, run.ID, streamDraftActive); err != nil {
			return Message{}, false, err
		}
	} else if _, err = tx.ExecContext(ctx, `UPDATE stream_drafts SET seq=0 WHERE run_id=? AND status=?`, run.ID, streamDraftActive); err != nil {
		// A text delta may have reserved this run's draft sequence; the answer
		// belongs after the newly delivered message.
		return Message{}, false, err
	}
	return m, false, tx.Commit()
}

// lastMessageBeat returns the run's latest say note or message, which rule 3 of
// the protocol promotes to the answer when the run ends with nothing else.
func (s *Store) lastMessageBeat(runID string) (Message, bool) {
	var m Message
	err := s.db.QueryRow(`SELECT id,conversation_id,seq,role,kind,sender_bot_id,run_id,content,created_at FROM messages
		WHERE run_id=? AND role='assistant' AND kind IN ('progress','segment') AND TRIM(content)<>''
		AND (client_message_id LIKE 'say-note:%' OR client_message_id LIKE 'chat-segment:%') ORDER BY seq DESC LIMIT 1`, runID).
		Scan(&m.ID, &m.ConversationID, &m.Seq, &m.Role, &m.Kind, &m.SenderBotID, &m.RunID, &m.Content, &m.CreatedAt)
	return m, err == nil
}

// promoteMessageBeat turns a say note or message into the run's visible answer:
// the stored kind becomes ” and a message event carries the change.
func (s *Store) promoteMessageBeat(m Message) (Message, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Message{}, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`UPDATE messages SET kind='' WHERE id=?`, m.ID); err != nil {
		return Message{}, err
	}
	m.Kind = ""
	b, err := json.Marshal(m)
	if err != nil {
		return Message{}, err
	}
	if _, err = tx.Exec(`INSERT INTO events(conversation_id,type,data,created_at) VALUES(?,?,?,?)`, m.ConversationID, "message", string(b), now()); err != nil {
		return Message{}, err
	}
	return m, tx.Commit()
}

// answeredEngine stands in for the model when a resumed run already holds its
// recorded answer: the run is finished from that record.
type answeredEngine struct{}

func (answeredEngine) Run(context.Context, runtime.Request) (runtime.Result, error) {
	return runtime.Result{TurnEnded: true}, nil
}

// forceMessageFor reports whether a run's model requests require a tool call, so
// that a model which tends to write its reply as plain text delivers it
// through send_message. The per-model fact is ReplyNeedsToolChoice in the provider model
// registry (measured: one model ended 19% of DM turns with plain text on
// tool_choice auto, and 0% when required). TOFI_FORCE_SAY=false turns the
// forcing off. It stays off where a plain-text ending is a
// legitimate outcome (a scheduled run that cannot produce its result), where the
// extra step changes how members talk (group chats, not yet measured), and for
// models with 95% or better adherence.
func forceMessageFor(c Conversation, r Run, model string) bool {
	if c.Kind != "dm" || !c.UserVisible || r.Kind == runKindSchedule || r.scheduleTask != nil || r.Kind == runKindTriage {
		return false
	}
	if !forceMessageEnvOn() {
		return false
	}
	return provider.ReplyNeedsToolChoice(model)
}

// forceMessageEnvOn is the operator switch: on unless TOFI_FORCE_SAY is a false value.
func forceMessageEnvOn() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("TOFI_FORCE_SAY"))) {
	case "off", "false", "0", "no":
		return false
	}
	return true
}

// runMadeSchedule reports whether this run completed a create_schedule or
// update_schedule call: future work promised through a schedule is real work.
func (s *Store) runMadeSchedule(runID string) bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM tool_activities WHERE run_id=? AND name IN ('create_schedule','update_schedule') AND status='completed'`, runID).Scan(&n)
	return n > 0
}

// sendMessageToolName is the structured-run tool that delivers text to a
// person. It was named "say" before 2026-11-16; stored rows with that name
// are read as send_message.
const sendMessageToolName = "send_message"

// isSendMessageTool reports whether name is send_message or its former name.
func isSendMessageTool(name string) bool {
	return name == sendMessageToolName || name == "say"
}
