package app

import (
	"database/sql"
	"slices"
	"strings"

	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

// A tool-backed task gets one bounded chance to compare its draft against the
// user's request before it becomes final. The agent owns the single repair
// budget; this callback only supplies the review instruction and never treats
// a draft as proof that work completed.
const taskCompletionFinalReminder = "Before sending the final answer, read your draft sentence by sentence against the tool results in this conversation.\n" + replyMatchesRecordPrinciple + `
` + deliveredAsRecipientPrinciple + `Then compare the user's requested deliverable, fields, and categories with the actual completed work and tool results in this conversation.
If any requested item remains unresolved, continue the remaining authorized work with relevant available and permitted tools while capacity remains. Give partial results only when the user asked for them or a concrete blocker prevents completion; a missing detail that a stated assumption can cover is no blocker, so deliver every part the request names on stated assumptions and drop a closing question those assumptions already settle. Do not stop after one lead or category. Each fact about the present world rests on this conversation's tool results or is marked as recalled from memory. Do not describe a category, source, or action as searched, checked, completed, unavailable, or verified unless the conversation contains evidence for that statement. Distinguish an attempted or failed route from an inspected result.
Do not broaden the request or replay an action with an uncertain outcome; inspect its current state first. Keep this review private. The person has not seen the draft immediately before this reminder. It goes out as it was with send_message keep_draft true; a corrected answer replaces it and then holds the complete substantive response. Preserve the tone and form the user asked for, including playful or interactive replies. The review itself is not reported unless the user asked for an audit.`

// replyMatchesRecordPrinciple is the part of every final review that holds the
// reply itself to the tool record: how far the work reached, what it produced,
// and where the results live. Whether the work is complete is a separate
// question, asked after it (D45).
const replyMatchesRecordPrinciple = `A statement of extent or number holds for exactly what the results show: a check that reached part of a set is reported as reaching that part, a count names what was counted, and an action is reported as done only when its result confirms it. Correct each sentence the record does not support, or do the work that makes it true. A fact the answer needs that the record lacks is checked in this turn and kept.
Whatever the work leaves behind that the person will rely on (files, stored state, schedules, Bot computer locations), the answer says what exists and where it lives, using the locations the tool results gave. Only what the person asked to receive is published; working files stay on the Bot computer.
State that a later run reads or compares against is left behind for the person too: the answer names where it is kept and what it holds, whether it sits in a file, in a schedule's instructions or in memory, even when the person never asked to receive it.`

// deliveredAsRecipientPrinciple asks for the check that D54 found missing: the
// product is judged as its recipient will meet it, not as it was written.
const deliveredAsRecipientPrinciple = `When the work produced something the person will open, read or run, judge the product as they will meet it. Confirm that you looked at it that way in this conversation: rendered images you viewed, pages as displayed, output as run. Confirm that each item the request names is present in it. A defect you saw is fixed before delivery, and anything you did not look at is reported as unchecked.
`

// noCompletionReviewTools never arm the review: they read context, manage
// memory, or talk to the user rather than doing the requested work.
var noCompletionReviewTools = append([]string{
	"get_context_usage", "inspect_recent_runs", "read_workspace_activity", "search_history", "ask_user_question", "request_approval", "request_takeover", "request_connection", "computer_help", "read_workflow_guide",
	"save_memory", "update_memory", "delete_memory", "list_memory", "send_chat_message", "send_message", "say", "react_to_message", "display_content",
	"list_mcp_servers", "search_mcp_catalog", "search_mcp_tools", "list_skills", "read_skill", "read_skill_file",
	// Browsing and pointing at the screen gather information; they are not the
	// deliverable, and a research answer needs no extra review turn.
	"computer_browser", "computer_desktop", "web_search", "web_fetch",
}, append(browserEngineToolNames(), desktopEngineToolNames()...)...)

// noCompletionReviewSQL is the constant SQL list of noCompletionReviewTools.
var noCompletionReviewSQL = "'" + strings.Join(noCompletionReviewTools, "','") + "'"

func completionReviewTool(name string) bool {
	return name != "" && !slices.Contains(noCompletionReviewTools, name)
}

// completionReviewWork arms the review only for a tool that may have done the
// requested work: read-only calls (identity risk Observation, e.g. a trusted
// read-only MCP tool) do not.
func completionReviewWork(name, risk string) bool {
	return completionReviewTool(name) && risk != tooloutcome.Observation
}

// hasCompletionReviewToolWork restores the review gate after a durable input
// continuation. The database is authoritative because the in-memory event
// observer is intentionally recreated for each runtime invocation. Activity
// rows carry no identity risk, so restored read-only calls still arm it.
func (s *Store) hasCompletionReviewToolWork(runID string) (bool, error) {
	var found int
	err := s.db.QueryRow(`SELECT EXISTS(
		SELECT 1 FROM tool_activities
		WHERE run_id=? AND status IN ('running','completed','failed')
		AND name NOT IN (`+noCompletionReviewSQL+`)
	)`, runID).Scan(&found)
	return found != 0, err
}

// reviewHaystack is the text a figure of a draft can be checked against: the
// results of the run's tool calls and the person's request (the run's trigger
// message and the person's messages since the run began).
func (s *Store) reviewHaystack(runID string) (string, error) {
	var b strings.Builder
	rows, err := s.db.Query(`SELECT result FROM tool_activities WHERE run_id=? AND status IN ('completed','failed') ORDER BY started_at`, runID)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var res sql.NullString
		if err := rows.Scan(&res); err != nil {
			rows.Close()
			return "", err
		}
		b.WriteString(res.String)
		b.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	req, err := s.db.Query(`SELECT m.content FROM messages m JOIN runs r ON r.id=? AND m.conversation_id=r.conversation_id
		WHERE m.id=r.trigger_message_id OR (m.role='user' AND m.created_at>=r.created_at)`, runID)
	if err != nil {
		return "", err
	}
	defer req.Close()
	for req.Next() {
		var c string
		if err := req.Scan(&c); err != nil {
			return "", err
		}
		b.WriteString(c)
		b.WriteByte('\n')
	}
	return b.String(), req.Err()
}

// taskCompletionFinalReview avoids an extra model turn for conversational
// replies that performed no substantive tool work. Collecting an ordinary
// answer in a QuestionCard alone does not turn a conversational reply into a
// second, audit-style response; subsequent substantive tools still do.
func taskCompletionFinalReview(observedToolWork func() bool) func(string) (string, error) {
	if observedToolWork == nil {
		return nil
	}
	return func(content string) (string, error) {
		if !observedToolWork() || strings.TrimSpace(content) == "" {
			return "", nil
		}
		return taskCompletionFinalReminder, nil
	}
}
