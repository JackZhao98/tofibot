package app

// Remembered approvals ("Approve and remember in this chat") are retired
// (owner, 2026-12-08): "Always allow" (mcp_standing_allowance.go) is the one
// way a person pre-approves a tool. What stays: the table and card columns
// (history), the actor and decision source that label old cards, and the
// claim-time withdrawal of a card a grant answered before the upgrade.

import (
	"database/sql"
	"encoding/json"
	"time"
)

// rememberedApprovalActor answered a card from a remembered grant. Host actor:
// the question route never accepts it. Old cards still carry it.
const rememberedApprovalActor = "remembered-approval"

// mcpDecisionSourceRemembered marks a card a remembered grant decided.
const mcpDecisionSourceRemembered = "remembered_approval"

func migrateRememberedApprovals(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS mcp_remembered_approvals(
id TEXT PRIMARY KEY,
account_id TEXT NOT NULL,
conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
bot_id TEXT NOT NULL,
source_question_id TEXT NOT NULL,
source_run_id TEXT NOT NULL,
server TEXT NOT NULL,
tool TEXT NOT NULL,
config_fingerprint TEXT NOT NULL,
tier_binding TEXT NOT NULL,
target_key TEXT NOT NULL,
target_kind TEXT NOT NULL,
target_summary TEXT NOT NULL DEFAULT '',
created_at TEXT NOT NULL,
created_by TEXT NOT NULL,
expires_at TEXT NOT NULL,
revoked_at TEXT NOT NULL DEFAULT '',
revoked_by TEXT NOT NULL DEFAULT '',
use_count INTEGER NOT NULL DEFAULT 0,
last_used_at TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS mcp_remembered_approvals_lookup ON mcp_remembered_approvals(conversation_id,server,tool,target_key);`); err != nil {
		return err
	}
	// The card row records what a grant made from it binds to. The values are
	// written by the gate from the real proposal, never from a request body.
	for _, col := range []struct{ name, ddl string }{
		{"server", `ALTER TABLE mcp_call_approvals ADD COLUMN server TEXT NOT NULL DEFAULT ''`},
		{"tool", `ALTER TABLE mcp_call_approvals ADD COLUMN tool TEXT NOT NULL DEFAULT ''`},
		{"config_fingerprint", `ALTER TABLE mcp_call_approvals ADD COLUMN config_fingerprint TEXT NOT NULL DEFAULT ''`},
		{"tier_binding", `ALTER TABLE mcp_call_approvals ADD COLUMN tier_binding TEXT NOT NULL DEFAULT ''`},
		{"target_key", `ALTER TABLE mcp_call_approvals ADD COLUMN target_key TEXT NOT NULL DEFAULT ''`},
		{"target_kind", `ALTER TABLE mcp_call_approvals ADD COLUMN target_kind TEXT NOT NULL DEFAULT ''`},
		{"target_summary", `ALTER TABLE mcp_call_approvals ADD COLUMN target_summary TEXT NOT NULL DEFAULT ''`},
		{"remember_eligible", `ALTER TABLE mcp_call_approvals ADD COLUMN remember_eligible INTEGER NOT NULL DEFAULT 0`},
		{"grant_id", `ALTER TABLE mcp_call_approvals ADD COLUMN grant_id TEXT NOT NULL DEFAULT ''`},
	} {
		if err := ensureColumn(db, "mcp_call_approvals", col.name, col.ddl); err != nil {
			return err
		}
	}
	// Retired (owner, 2026-12-08): "Always allow" is the one standing
	// permission. Live grants end here so the table matches what decides.
	_, err := db.Exec(`UPDATE mcp_remembered_approvals SET revoked_at=?,revoked_by='retired' WHERE revoked_at=''`, now())
	return err
}

// mcpRunRootedInSchedule is scheduleTaskForRun's predicate on the caller's
// querier (safe inside a transaction).
func mcpRunRootedInSchedule(db reviewQuerier, r Run) (bool, error) {
	if r.ParentRunID == "" || r.Kind == runKindSchedule {
		return r.Kind == runKindSchedule, nil
	}
	var rooted bool
	err := db.QueryRow(`WITH RECURSIVE ancestors(id,parent_run_id,depth) AS (
		SELECT id,parent_run_id,0 FROM runs WHERE id=?
		UNION
		SELECT parent.id,parent.parent_run_id,child.depth+1 FROM runs parent JOIN ancestors child ON parent.id=child.parent_run_id WHERE child.depth<?
	)
	SELECT EXISTS(SELECT 1 FROM ancestors a JOIN schedule_occurrences o ON o.run_id=a.id JOIN runs root ON root.id=o.run_id AND root.kind=?)`, r.ID, maxMCPAuthorizationAncestry, runKindSchedule).Scan(&rooted)
	return rooted, err
}

// withdrawRememberedAnswer returns a card a retired grant answered to a person.
func withdrawRememberedAnswer(tx *sql.Tx, c Conversation, q Question) error {
	q.Status, q.Answer, q.AnsweredBy, q.UpdatedAt = questionPending, nil, "", now()
	if deadline, e := time.Parse(time.RFC3339Nano, q.ExpiresAt); e != nil || !time.Now().Before(deadline) {
		q.Status = questionExpired
	}
	if q.Approval != nil && q.Approval.Review != nil {
		q.Approval.Review.DecisionSource = ""
		q.Approval.Review.Status = "human_required"
		q.Approval.Review.Reason = "Approvals remembered in a chat were retired; a person decides this call (or allows the tool for good)."
	}
	raw := ""
	if q.Approval != nil {
		b, _ := json.Marshal(q.Approval)
		raw = string(b)
	}
	if _, err := tx.Exec(`UPDATE questions SET status=?,answer_json=NULL,answered_by=NULL,approval_json=?,updated_at=? WHERE id=?`, q.Status, raw, q.UpdatedAt, q.ID); err != nil {
		return err
	}
	return insertRecoveryEvent(tx, c.ID, "question", q.Card(), q.UpdatedAt)
}
