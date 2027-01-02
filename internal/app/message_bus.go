package app

// Unified message addressing, first cut. Until now steering could only reach
// a Bot's latest steerable run in a conversation (steerTargetTx): a message
// meant for one background task could land in whatever run happened to be
// newest. An address names the destination at one of three levels — a Bot
// (latest steerable run, the old behavior), a task (the run holding it), or
// an exact run — and resolution either lands on that run or fails; it never
// silently falls back to a different run.
//
// Permission tiers: the person may steer any steerable run in the
// conversation. A Bot may steer only work it gave out: a task it assigned,
// or a run in the delegation subtree under one of its own runs. A Bot never
// steers itself or a peer's unrelated run; that stays a new message or a
// delegation, so steering cannot become a side channel around task ownership.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

var (
	errAddressNotFound  = errors.New("addressed task or run not found")
	errSteerForbidden   = errors.New("sender may not steer this run")
	errAddressAmbiguous = errors.New("address names conflicting destinations")
)

// messageAddress is one destination on the bus. BotID alone means the Bot's
// latest steerable run; TaskID and RunID pin the exact work. When several
// fields are set they must agree.
type messageAddress struct {
	BotID  string
	TaskID string
	RunID  string
}

func (a messageAddress) pinned() bool { return a.TaskID != "" || a.RunID != "" }

// steerSender is who asks to steer: the person, or a Bot in a run.
type steerSender struct {
	Person bool
	BotID  string
	RunID  string
}

// steerableRunTx reports whether run id can take steering input now, with the
// same predicates steerTargetTx applies to its candidates.
func steerableRunTx(tx *sql.Tx, runID string) (bool, error) {
	var ok bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM runs r WHERE r.id=?
		AND r.kind NOT IN ('triage','schedule')
		AND (r.status='running' OR (r.status IN ('waiting','queued') AND EXISTS(SELECT 1 FROM run_input_waits w WHERE w.run_id=r.id AND w.state='waiting')))
		AND NOT EXISTS(SELECT 1 FROM run_say_answers a WHERE a.run_id=r.id)
		AND NOT EXISTS(SELECT 1 FROM approval_expiry_recoveries e WHERE e.run_id=r.id)
		AND NOT EXISTS(SELECT 1 FROM run_steering l JOIN runs n ON n.id=l.new_run_id WHERE l.old_run_id=r.id AND n.status IN ('queued','running')))`, runID).Scan(&ok)
	return ok, err
}

// resolveSteerAddressTx resolves an address inside conv to the exact run that
// takes the steering input and that run's Bot. A pinned address that is gone,
// finished, or no longer steerable returns errSteerTargetChanged rather than
// retargeting; an address outside the conversation is not found; a sender
// outside the permission tiers gets errSteerForbidden.
func resolveSteerAddressTx(tx *sql.Tx, conv string, addr messageAddress, sender steerSender) (runID, botID string, err error) {
	if !addr.pinned() {
		if addr.BotID == "" {
			return "", "", errAddressNotFound
		}
		if err = checkSteerPermissionTx(tx, conv, addr, "", sender); err != nil {
			return "", "", err
		}
		runID, err = steerTargetTx(tx, conv, addr.BotID)
		return runID, addr.BotID, err
	}

	// Pin the run: directly, or through the task that holds it.
	taskBot, taskAssigner := "", ""
	if addr.TaskID != "" {
		var assignee, status string
		err = tx.QueryRow(`SELECT bot_id,assignee_run_id,assigner_bot_id,status FROM work_items
			WHERE id=? AND (conversation_id=? OR work_conversation_id=?)`, addr.TaskID, conv, conv).
			Scan(&taskBot, &assignee, &taskAssigner, &status)
		if err == sql.ErrNoRows {
			return "", "", errAddressNotFound
		}
		if err != nil {
			return "", "", err
		}
		if status == "done" || status == "cancelled" || status == "failed" || assignee == "" {
			return "", "", errSteerTargetChanged
		}
		if addr.RunID != "" && addr.RunID != assignee {
			return "", "", errAddressAmbiguous
		}
		runID = assignee
	} else {
		runID = addr.RunID
	}

	var runBot, runConv, originConv string
	err = tx.QueryRow(`SELECT bot_id,conversation_id,origin_conversation_id FROM runs WHERE id=?`, runID).
		Scan(&runBot, &runConv, &originConv)
	if err == sql.ErrNoRows {
		return "", "", errAddressNotFound
	}
	if err != nil {
		return "", "", err
	}
	if runConv != conv && originConv != conv {
		return "", "", errAddressNotFound
	}
	if addr.BotID != "" && addr.BotID != runBot {
		return "", "", errAddressAmbiguous
	}
	if taskBot != "" && taskBot != runBot {
		return "", "", errAddressAmbiguous
	}
	if err = checkSteerPermissionTx(tx, conv, addr, taskAssigner, sender); err != nil {
		return "", "", err
	}
	ok, err := steerableRunTx(tx, runID)
	if err != nil {
		return "", "", err
	}
	if !ok {
		return "", "", errSteerTargetChanged
	}
	return runID, runBot, nil
}

// checkSteerPermissionTx enforces the tiers. taskAssigner is the Bot that
// gave the addressed task, when the address named one.
func checkSteerPermissionTx(tx *sql.Tx, conv string, addr messageAddress, taskAssigner string, sender steerSender) error {
	if sender.Person {
		return nil
	}
	if sender.BotID == "" {
		return errSteerForbidden
	}
	// A Bot never steers its own work: that is its next turn, not a message.
	if addr.BotID != "" && addr.BotID == sender.BotID {
		return errSteerForbidden
	}
	if taskAssigner != "" && taskAssigner == sender.BotID {
		return nil
	}
	// Otherwise the addressed run must sit in the delegation subtree under
	// one of the sender's runs (the sender gave the work, directly or not).
	if addr.RunID == "" && addr.TaskID == "" {
		return errSteerForbidden
	}
	runID := addr.RunID
	if runID == "" {
		// Task address without an assigner match: resolve its holder run.
		if err := tx.QueryRow(`SELECT assignee_run_id FROM work_items WHERE id=?`, addr.TaskID).Scan(&runID); err != nil {
			return errSteerForbidden
		}
	}
	var under bool
	err := tx.QueryRow(`WITH RECURSIVE ancestors(id,parent_run_id,bot_id) AS (
		SELECT id,parent_run_id,bot_id FROM runs WHERE id=?
		UNION
		SELECT parent.id,parent.parent_run_id,parent.bot_id FROM runs parent JOIN ancestors child ON parent.id=child.parent_run_id
	) SELECT EXISTS(SELECT 1 FROM ancestors WHERE bot_id=? AND id<>?)`, runID, sender.BotID, runID).Scan(&under)
	if err != nil {
		return err
	}
	if !under {
		return errSteerForbidden
	}
	return nil
}

const steerToolDescription = "Send guidance to one exact piece of work already running: a task you gave (task_id) or a run under work you gave (run_id). It lands in that run at its next boundary, not in the member's latest run, and starts no new task. Use it to correct, narrow or add to work in flight. It cannot steer your own work or a peer's unrelated work; for that, delegate or send a message. If the addressed work has ended, the call fails instead of retargeting."

// steerTool is the Bot side of the bus: addressed guidance to work the
// caller gave out, delivered as an inbox row pinned to the exact run.
func (s *Server) steerTool(c Conversation, r Run) Tool {
	return Tool{Name: "steer", Description: steerToolDescription, Local: true,
		Parameters: objectSchema(map[string]any{
			"task_id": stringProp("Exact id of a task you gave that is still being held."),
			"run_id":  stringProp("Exact id of a run under work you gave."),
			"content": stringProp("The guidance: what changes, what to keep, what to stop."),
		}, []string{"content"}),
		Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			var in struct {
				TaskID  string `json:"task_id"`
				RunID   string `json:"run_id"`
				Content string `json:"content"`
			}
			if json.Unmarshal(raw, &in) != nil {
				return "", errors.New("invalid steer arguments")
			}
			in.Content = strings.TrimSpace(in.Content)
			addr := messageAddress{TaskID: strings.TrimSpace(in.TaskID), RunID: strings.TrimSpace(in.RunID)}
			if in.Content == "" || !addr.pinned() {
				return "", taskRefusal("steer_address_required", "Give content and one address: task_id of a task you gave, or run_id under work you gave.")
			}
			tx, err := s.store.db.Begin()
			if err != nil {
				return "", err
			}
			defer tx.Rollback()
			runID, botID, err := resolveSteerAddressTx(tx, c.ID, addr, steerSender{BotID: r.BotID, RunID: r.ID})
			if err != nil {
				switch {
				case errors.Is(err, errSteerForbidden):
					return "", taskRefusal("steer_forbidden", "You may steer only work you gave: a task you assigned, or a run under your own delegation.")
				case errors.Is(err, errAddressNotFound):
					return "", taskRefusal("address_not_found", "The addressed task or run was not found in this conversation.")
				case errors.Is(err, errAddressAmbiguous):
					return "", taskRefusal("address_ambiguous", "task_id and run_id name different work; give one address.")
				case errors.Is(err, errSteerTargetChanged):
					return "", taskRefusal("steer_target_changed", "The addressed work no longer accepts guidance. Delegate a new task if it is still needed.")
				}
				return "", err
			}
			if err = addInboxTx(tx, InboxItem{
				BotID: botID, ConversationID: c.ID, Kind: inboxSteer, TaskID: addr.TaskID,
				Body: trimRunes(in.Content, 2400), ParentRun: runID, Anchor: r.ID,
			}); err != nil {
				return "", err
			}
			if err = tx.Commit(); err != nil {
				return "", err
			}
			s.store.wakeSteering(runID)
			return receiptJSON(map[string]any{"steered": true, "run_id": runID, "bot_id": botID, "task_id": addr.TaskID})
		}}
}
