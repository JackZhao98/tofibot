package app

// Checklist verification: a step may declare a criterion the host can check
// itself (an attachment or message exists, another task is done, the
// evidence output is non-empty). The holder's claim that a step is done is
// then not enough: updateTask runs the check, records the outcome on the
// step, and a failed check keeps the step open with the reason recorded.
// The criterion is declared when the step is added (add_steps) or, at the
// latest, in the call that first tries to end the step; once declared it
// cannot be swapped for an easier one at completion time.

import (
	"database/sql"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// checklistActive is reported by the holder for the step it works on
	// now. It is stored as open with started_at set, so the checkpoint
	// survives an interruption and a resumed run sees where work stopped.
	checklistActive = "active"

	verifyAttachmentExists = "attachment_exists"
	verifyMessageExists    = "message_exists"
	verifyTaskDone         = "task_done"
	verifyOutputNonempty   = "output_nonempty"

	verifyPassed = "passed"
	verifyFailed = "failed"

	maxChecklistEvidence = 2000
	maxVerifyTarget      = 200
)

// ChecklistStep is one step of a decomposed task: its text and, optionally,
// the host-checkable criterion that must hold before it may end as done.
type ChecklistStep struct {
	Text         string `json:"text"`
	VerifyKind   string `json:"verify_kind,omitempty"`
	VerifyTarget string `json:"verify_target,omitempty"`
}

func validateVerifySpec(kind, target string) error {
	switch kind {
	case "":
		if target != "" {
			return taskRefusal("checklist_verify_invalid", "A verify target needs a verify kind.")
		}
	case verifyAttachmentExists, verifyMessageExists, verifyTaskDone:
		if target == "" || utf8.RuneCountInString(target) > maxVerifyTarget {
			return taskRefusal("checklist_verify_invalid", fmt.Sprintf("Verify kind %s needs a target id of 1-%d characters.", kind, maxVerifyTarget))
		}
	case verifyOutputNonempty:
		if target != "" {
			return taskRefusal("checklist_verify_invalid", "Verify kind output_nonempty takes no target; the evidence is the output.")
		}
	default:
		return taskRefusal("checklist_verify_invalid", "A verify kind is attachment_exists, message_exists, task_done or output_nonempty.")
	}
	return nil
}

// checkVerify runs one declared criterion against host records. It returns
// whether it holds and a short detail that is stored on the step either way.
func checkVerify(q queryer, kind, target, evidence string) (bool, string) {
	switch kind {
	case verifyAttachmentExists:
		var name, expired string
		var size int64
		err := q.QueryRow(`SELECT name,size,COALESCE(expired_at,'') FROM attachments WHERE id=?`, target).Scan(&name, &size, &expired)
		if err != nil {
			return false, fmt.Sprintf("attachment %s does not exist", target)
		}
		if expired != "" {
			return false, fmt.Sprintf("attachment %s (%s) has expired", target, name)
		}
		return true, fmt.Sprintf("attachment %s (%s, %d bytes) exists", target, name, size)
	case verifyMessageExists:
		var n int
		if err := q.QueryRow(`SELECT COALESCE(length(content),0) FROM messages WHERE id=?`, target).Scan(&n); err != nil || n == 0 {
			return false, fmt.Sprintf("message %s does not exist or is empty", target)
		}
		return true, fmt.Sprintf("message %s exists (%d characters)", target, n)
	case verifyTaskDone:
		var status string
		if err := q.QueryRow(`SELECT status FROM work_items WHERE id=?`, target).Scan(&status); err != nil {
			return false, fmt.Sprintf("task %s does not exist", target)
		}
		if status != "done" {
			return false, fmt.Sprintf("task %s is %s, not done", target, status)
		}
		return true, fmt.Sprintf("task %s is done", target)
	case verifyOutputNonempty:
		n := utf8.RuneCountInString(strings.TrimSpace(evidence))
		if n == 0 {
			return false, "no evidence output was given"
		}
		return true, fmt.Sprintf("evidence output is %d characters", n)
	}
	return false, "unknown verify kind " + kind
}

// verifyChecklistChangesTx checks every step a holder tries to end as done
// against its declared criterion and records each outcome on the step. It
// returns a refusal for the first failed or swapped criterion; the caller
// commits so the recorded failure survives, and applies no other change of
// the call. A nil refusal means every declared criterion holds.
func verifyChecklistChangesTx(tx *sql.Tx, taskID string, changes []ChecklistChange, t string) (error, error) {
	for _, change := range changes {
		if change.Status != checklistDone {
			continue
		}
		var kind, target, evidence string
		err := tx.QueryRow(`SELECT verify_kind,verify_target,evidence FROM task_checklist WHERE task_id=? AND item_id=?`, taskID, change.ID).Scan(&kind, &target, &evidence)
		if err == sql.ErrNoRows {
			continue // the item loop reports the unknown id
		}
		if err != nil {
			return nil, err
		}
		declared := kind != ""
		if declared && change.VerifyKind != "" && (change.VerifyKind != kind || (change.VerifyTarget != "" && change.VerifyTarget != target)) {
			return taskRefusal("checklist_verify_locked", fmt.Sprintf("This step declared verify %s %s when it was planned; that criterion cannot be changed while ending it. Meet it, or edit the step with a reason first.", kind, target)), nil
		}
		if !declared {
			kind, target = strings.TrimSpace(change.VerifyKind), strings.TrimSpace(change.VerifyTarget)
			if err := validateVerifySpec(kind, target); err != nil {
				return err, nil
			}
		}
		if kind == "" {
			continue
		}
		if e := strings.TrimSpace(change.Evidence); e != "" {
			evidence = e
		}
		if utf8.RuneCountInString(evidence) > maxChecklistEvidence {
			return taskRefusal("checklist_evidence_too_long", fmt.Sprintf("Evidence holds at most %d characters.", maxChecklistEvidence)), nil
		}
		passed, detail := checkVerify(tx, kind, target, evidence)
		status := verifyPassed
		if !passed {
			status = verifyFailed
		}
		if _, err := tx.Exec(`UPDATE task_checklist SET verify_kind=?,verify_target=?,verify_status=?,verify_detail=?,verify_at=?,evidence=?,updated_at=? WHERE task_id=? AND item_id=?`,
			kind, target, status, detail, t, evidence, t, taskID, change.ID); err != nil {
			return nil, err
		}
		if !passed {
			return taskRefusal("checklist_verify_failed", fmt.Sprintf("The host check for this step failed, so it stays open: %s. Produce the evidence, then end the step again.", detail)), nil
		}
	}
	return nil, nil
}

// failedVerifyCount counts steps whose last host check failed. Such a task
// is not accepted as done until the check passes or the step is edited.
func failedVerifyCount(q queryer, taskID string) int {
	var n int
	_ = q.QueryRow(`SELECT COUNT(*) FROM task_checklist WHERE task_id=? AND verify_status='failed' AND status<>'done'`, taskID).Scan(&n)
	return n
}

// checklistRecap is the compact progress line of a decomposed task: how many
// steps are done, what is blocked or failed its check, and what is next.
// Empty when the task has no checklist.
func checklistRecap(items []ChecklistItem) string {
	if len(items) == 0 {
		return ""
	}
	done, blocked := 0, 0
	var next, failed string
	for _, item := range items {
		switch item.Status {
		case checklistDone, checklistSkipped:
			done++
		case checklistBlocked:
			blocked++
		case checklistOpen:
			if next == "" || item.StartedAt != "" {
				if next == "" {
					next = item.Text
				}
				if item.StartedAt != "" {
					next = item.Text + " (in progress)"
				}
			}
		}
		if item.VerifyStatus == verifyFailed && item.Status != checklistDone && failed == "" {
			failed = item.Text
		}
	}
	parts := []string{fmt.Sprintf("%d/%d done", done, len(items))}
	if blocked > 0 {
		parts = append(parts, fmt.Sprintf("%d blocked", blocked))
	}
	if failed != "" {
		parts = append(parts, "verify failed: "+trimRunes(failed, 80))
	}
	if next != "" {
		parts = append(parts, "next: "+trimRunes(next, 120))
	}
	return strings.Join(parts, "; ")
}
