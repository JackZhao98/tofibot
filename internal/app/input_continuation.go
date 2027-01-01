package app

// Human-input continuations are safe checkpoints, not a general tool replay
// log. Once claimed, a crash must interrupt the run: subsequent tool effects
// may already have happened and must never be guessed or replayed.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/JackZhao98/tofibot/internal/tooloutcome"
	"time"
)

const maxInputCheckpointBytes = 16 << 20

func migrateInputContinuations(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS run_input_waits (
		run_id TEXT PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
		question_id TEXT NOT NULL UNIQUE REFERENCES questions(id) ON DELETE CASCADE,
		checkpoint_json TEXT NOT NULL,
		state TEXT NOT NULL CHECK(state IN ('waiting','claimed')),
		created_at TEXT NOT NULL
	);
	CREATE TRIGGER IF NOT EXISTS input_wait_terminal_cleanup AFTER UPDATE OF status ON runs
	WHEN NEW.status NOT IN ('queued','running','waiting')
	BEGIN
		UPDATE questions SET status=CASE WHEN NEW.status IN ('cancelled','interrupted') THEN 'cancelled' ELSE 'run_done' END,
			updated_at=NEW.updated_at WHERE run_id=NEW.id AND status='pending';
		DELETE FROM run_input_waits WHERE run_id=NEW.id;
	END;`)
	return err
}

// SaveInputContinuation commits the checkpoint and waiting state together.
// A fast answer is allowed to arrive before this transaction; the worker will
// notice it immediately after its current execution has fully unwound.
func (s *Store) SaveInputContinuation(ctx context.Context, runID, questionID string, checkpoint json.RawMessage) error {
	if len(checkpoint) == 0 || len(checkpoint) > maxInputCheckpointBytes || !json.Valid(checkpoint) {
		return errors.New("invalid user-input checkpoint")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := scanRun(tx.QueryRowContext(ctx, `SELECT id,conversation_id,bot_id,status,error,parent_run_id,model,kind,origin_conversation_id,trigger_message_id,queue_seq,created_at,updated_at FROM runs WHERE id=?`, runID))
	if err != nil {
		return err
	}
	if r.Status != "running" {
		return context.Canceled
	}
	q, err := scanQuestion(tx.QueryRowContext(ctx, `SELECT `+questionColumns+` FROM questions WHERE id=?`, questionID))
	if err != nil {
		return err
	}
	if q.RunID != r.ID || q.BotID != r.BotID || q.ConversationID != r.ConversationID || q.Status == questionRunDone {
		return errors.New("question does not belong to the active run")
	}
	var steered bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM run_steering WHERE old_run_id=?)`, runID).Scan(&steered); err != nil {
		return err
	}
	if steered {
		return errors.New("user input superseded by a newer request")
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO run_input_waits(run_id,question_id,checkpoint_json,state,created_at) VALUES(?,?,?,'waiting',?)
		ON CONFLICT(run_id) DO UPDATE SET question_id=excluded.question_id,checkpoint_json=excluded.checkpoint_json,state='waiting',created_at=excluded.created_at
		WHERE run_input_waits.state='claimed' AND (run_input_waits.question_id<>excluded.question_id
		OR EXISTS(SELECT 1 FROM questions WHERE id=excluded.question_id AND type='approval' AND status='expired'))`, runID, questionID, string(checkpoint), now())
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return errors.New("input checkpoint already exists")
	}
	r.Status, r.Error, r.UpdatedAt = runWaiting, "", now()
	if _, err = tx.ExecContext(ctx, `UPDATE runs SET status=?,error=NULL,updated_at=? WHERE id=?`, r.Status, r.UpdatedAt, r.ID); err != nil {
		return err
	}
	if err = insertRecoveryEvent(tx, r.ConversationID, "run", r, r.UpdatedAt); err != nil {
		return err
	}
	if err = recordNeedsYouTx(tx, r.ID, questionID); err != nil {
		return err
	}
	if q.Type == questionApproval && q.Status == questionExpired {
		if err = insertRecoveryEvent(tx, q.ConversationID, "question", q.Card(), r.UpdatedAt); err != nil {
			return err
		}
		if err = enqueueApprovalExpiryTx(tx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// refreshInputWaits promotes only answered/cancelled/expired checkpointed
// waits. Scheduled collaboration waits share the status but never this table.
func (s *Store) refreshInputWaits(conv string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT q.id FROM questions q JOIN run_input_waits w ON w.question_id=q.id JOIN runs r ON r.id=w.run_id
		WHERE r.conversation_id=? AND r.status='waiting' AND w.state='waiting'`, conv)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		q, e := scanQuestion(tx.QueryRow(`SELECT `+questionColumns+` FROM questions WHERE id=?`, id))
		if e != nil {
			return e
		}
		if (q.Status == questionPending || q.Type == questionApproval && q.Status == questionAnswered && string(q.Answer) == "true") && q.ExpiresAt != "" {
			deadline, e := time.Parse(time.RFC3339Nano, q.ExpiresAt)
			if e != nil && q.Type != questionApproval {
				return e
			}
			if e != nil || !time.Now().Before(deadline) {
				q.Status, q.UpdatedAt, q.Resumable = questionExpired, now(), q.Type == questionApproval
				if _, e = tx.Exec(`UPDATE questions SET status=?,updated_at=? WHERE id=? AND status IN ('pending','answered')`, q.Status, q.UpdatedAt, q.ID); e != nil {
					return e
				}
				if e = insertRecoveryEvent(tx, q.ConversationID, "question", q.Card(), q.UpdatedAt); e != nil {
					return e
				}
			}
		}
		if q.Type == questionApproval && q.Status == questionExpired && !degradableApproval(q) {
			if e = enqueueApprovalExpiryTx(tx, q); e != nil {
				return e
			}
			continue
		}
		if q.Status != questionAnswered && q.Status != questionCancelled && q.Status != questionExpired {
			continue
		}
		if _, e = tx.Exec(`UPDATE runs SET status='queued',updated_at=? WHERE id=? AND status='waiting'`, now(), q.RunID); e != nil {
			return e
		}
		r, e := scanRun(tx.QueryRow(`SELECT id,conversation_id,bot_id,status,error,parent_run_id,model,kind,origin_conversation_id,trigger_message_id,queue_seq,created_at,updated_at FROM runs WHERE id=?`, q.RunID))
		if e != nil {
			return e
		}
		if e = insertRecoveryEvent(tx, r.ConversationID, "run", r, r.UpdatedAt); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// claimInputContinuation is the claim without the boundary details; see
// claimRun, which is the single queued->running transition.
func (s *Store) claimInputContinuation(ctx context.Context, runID string) (json.RawMessage, Question, bool, error) {
	claim, ok, err := s.claimRun(ctx, runID)
	return claim.Continuation, claim.Question, ok, err
}

func (s *Store) hasInputWait(conv string) bool {
	var found bool
	_ = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM run_input_waits w JOIN runs r ON r.id=w.run_id WHERE r.conversation_id=? AND r.status='waiting' AND w.state='waiting')`, conv).Scan(&found)
	return found
}

func (s *Store) preservesInputWait(runID string) bool {
	var found bool
	_ = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM run_input_waits w JOIN runs r ON r.id=w.run_id WHERE r.id=? AND r.status IN ('waiting','queued') AND w.state='waiting')`, runID).Scan(&found)
	return found
}

// A newer human message is steering, not an answer to the old card. A person's
// message to a Bot that is parked on a card is queued for it and the card stays
// (decision 0062, Q6): the run reads the message when it resumes, so a parked
// run with an unread message is never settled here. What this still settles is a
// wait with a successor made by a delegation or a mention wake (a steering
// edge): the wait is cancelled and its completed artifacts pass to the
// successor, exactly as running work does at its next model boundary.
func supersedeInputWaitsTx(tx *sql.Tx, conv string) error {
	rows, err := tx.Query(`SELECT r.id FROM runs r JOIN run_input_waits w ON w.run_id=r.id
		WHERE r.conversation_id=? AND r.status IN ('waiting','queued') AND w.state='waiting'
		AND EXISTS(SELECT 1 FROM run_steering link JOIN runs n ON n.id=link.new_run_id WHERE link.old_run_id=r.id AND n.status='queued')
		AND NOT EXISTS(SELECT 1 FROM bot_inbox b WHERE b.kind='user_message' AND b.parent_run=r.id AND b.consumed_at='')`, conv)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		var successor string
		if err = tx.QueryRow(`SELECT n.id FROM run_steering link JOIN runs n ON n.id=link.new_run_id WHERE link.old_run_id=? AND n.status='queued' ORDER BY n.queue_seq DESC,n.created_at DESC,n.id DESC LIMIT 1`, id).Scan(&successor); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE run_attachments SET run_id=? WHERE run_id=?`, successor, id); err != nil {
			return err
		}
		if err = interruptToolActivitiesTx(tx, id, now()); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE stream_drafts SET status='cancelled',updated_at=? WHERE run_id=? AND status='active'`, now(), id); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE runs SET status='cancelled',error='steered by newer user message',updated_at=? WHERE id=?`, now(), id); err != nil {
			return err
		}
		r, err := scanRun(tx.QueryRow(`SELECT id,conversation_id,bot_id,status,error,parent_run_id,model,kind,origin_conversation_id,trigger_message_id,queue_seq,created_at,updated_at FROM runs WHERE id=?`, id))
		if err != nil {
			return err
		}
		if err = insertRecoveryEvent(tx, r.ConversationID, "run", r, r.UpdatedAt); err != nil {
			return err
		}
	}
	return nil
}

// Resume values remain ordinary tool output. Missing/expired secrets are
// explicitly marked for re-request; never restore a cleared vault reference
// or place a password value in the provider transcript/checkpoint.
func (s *Server) inputResumeResult(q Question) string {
	if isHandoverType(q.Type) {
		return handoverResult(q)
	}
	if q.Status == questionExpired && degradableApproval(q) {
		return approvalExpiredDegradeOutcome().JSON()
	}
	if q.Status == questionCancelled && q.AnsweredBy == questionSupersededBy {
		return supersededResult
	}
	if q.Status != questionAnswered {
		b, _ := json.Marshal(map[string]string{"status": q.Status})
		return string(b)
	}
	if outcome := s.inputResumeOutcome(q); outcome != nil {
		return outcome.JSON()
	}

	if q.Type != questionForm {
		return string(q.Answer)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(q.Answer, &fields) != nil {
		return `{"status":"invalid_answer"}`
	}
	for _, field := range q.Fields {
		if field.Type != "password" {
			continue
		}
		var answer formSecretAnswer
		if json.Unmarshal(fields[field.ID], &answer) != nil || answer.SecretRef == "" {
			continue
		}
		valid := false
		if v := s.secretVault; v != nil {
			v.mu.Lock()
			r, ok := v.records[answer.SecretRef]
			created, e := time.Parse(time.RFC3339Nano, r.CreatedAt)
			valid = ok && e == nil && time.Since(created) <= secretReferenceLifetime && r.Status == "ready" && r.RunID == q.RunID && r.BotID == q.BotID && r.ConversationID == q.ConversationID
			v.mu.Unlock()
		}
		if !valid {
			again := "ask_user_form"
			if q.isPrivateInput() {
				again = "request_secret_input"
			}
			expired, _ := json.Marshal(map[string]any{"status": "secret_expired", "value_hidden": true, "action_required": secretRerequestText(again), "next_action": secretRerequestNext})
			fields[field.ID] = expired
		}
	}
	b, _ := json.Marshal(fields)
	return string(b)
}

// Only the backend approval binding may create control metadata. User answers
// and returned JSON remain ordinary content even if they resemble an Outcome.
func (s *Server) inputResumeOutcome(q Question) *tooloutcome.Outcome {
	if q.Status == questionExpired && degradableApproval(q) {
		o := approvalExpiredDegradeOutcome()
		return &o
	}
	if q.Type != questionApproval || q.Status != questionAnswered {
		return nil
	}
	if q.Approval != nil && q.Approval.Action == assistantApprovalAction && q.Approval.Payload != "" && q.Approval.Review == nil {
		o := assistantApprovalOutcome(string(q.Answer) == "true")
		return &o
	}
	var bound bool
	_ = s.store.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM mcp_call_approvals WHERE question_id=?)`, q.ID).Scan(&bound)
	if bound {
		o := mcpApprovalRecordedOutcome()
		if string(q.Answer) != "true" {
			o = tooloutcome.New(tooloutcome.Denied, "approval_denied", "not_executed", "The human did not approve this external tool call. Do not execute or repeat it.", "explain_blocker")
		}
		return &o
	}
	// A host action card (guarded browser/computer action): the approval
	// covers exactly the bound payload, claimed once when the model repeats
	// the identical action. A denial skips that action; the run continues.
	if q.Approval != nil && q.Approval.DegradeOnExpiry && q.Approval.Payload != "" && q.Approval.Review == nil && !q.Approval.ReviewOnly {
		o := hostActionApprovalOutcome(string(q.Answer) == "true")
		return &o
	}
	return nil
}

// Shared native control record, never inferred from returned tool text.
func mcpApprovalRecordedOutcome() tooloutcome.Outcome {
	return tooloutcome.New("approval_recorded", "approval_recorded", "not_executed", "The human approved this exact call; it has not executed yet. Call call_mcp_tool again now with the identical name and arguments. Do not search, refresh schemas or inspect first, and do not change any argument.", "repeat_exact_call")
}

// supersededResult is what a run reads when the person wrote instead of
// answering its card. The words are fixed; the person's message itself reaches
// the run through the inbox, not through this result.
const supersededResult = `{"status":"cancelled","reason":"superseded_by_user_message","executed":false,"note":"The person sent a new message instead of answering. This proposal was cancelled and must not be executed. Read their new message and follow up on it: revise the proposal, answer, or ask again."}`
