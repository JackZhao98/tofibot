package app

// Volatile subagents: a Bot spawns a short-lived copy of itself for one
// self-contained task. The subagent is an independent run in a hidden
// conversation (never in the sidebar, never a persisted Bot), runs beside
// the Bot's own lane under a small concurrency cap, and its result returns
// to the spawning conversation as a follow-up run the Bot recaps from.
// Subagents are leaves: they cannot spawn or delegate further.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	runKindSubagent = "subagent"

	maxSubagentsPerBot   = 3
	subagentDefaultSecs  = 1800
	subagentMaxSecs      = 7200
	subagentBriefMaxRune = 8000
)

const spawnSubagentDescription = "Spawn a volatile subagent: a short-lived copy of yourself that works on one self-contained task in parallel while you keep going. It is not a member and does not appear in the sidebar. Write the brief to stand alone: goal, sources, result form, limits. The call returns a receipt at once; the result returns later as an event that wakes you, so do not poll. At most 3 subagents run at once. Optionally name a model, restrict tools to an allowlist of tool names, and set timeout_seconds. Use delegate instead when a named member should own the work."

func (s *Server) spawnSubagentTool(c Conversation, r Run) Tool {
	return Tool{Name: "spawn_subagent", Description: spawnSubagentDescription, Local: true,
		Parameters: objectSchema(map[string]any{
			"task":            stringProp("The self-contained brief: goal, sources, result form, limits."),
			"title":           stringProp("A short name for the task."),
			"model":           stringProp("Optional model id for the subagent; empty follows your model."),
			"tools":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional allowlist of tool names the subagent may use. Empty means your usual tools, minus spawning and delegating."},
			"timeout_seconds": map[string]any{"type": "integer", "description": "How long the subagent may run, in seconds (default 1800, max 7200)."},
		}, []string{"task"}),
		Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			var in struct {
				Task    string   `json:"task"`
				Title   string   `json:"title"`
				Model   string   `json:"model"`
				Tools   []string `json:"tools"`
				Timeout int      `json:"timeout_seconds"`
			}
			if json.Unmarshal(raw, &in) != nil {
				return "", errors.New("invalid spawn_subagent arguments")
			}
			run, err := s.store.spawnSubagent(c, r, strings.TrimSpace(in.Task), strings.TrimSpace(in.Title), strings.TrimSpace(in.Model), in.Tools, in.Timeout)
			if err != nil {
				return "", err
			}
			s.startConversationWorker(run.ConversationID)
			return receiptJSON(map[string]any{
				"subagent_run_id": run.ID, "status": run.Status,
				"note": "The subagent works in parallel. Its result returns to this conversation as an event that wakes you; do not poll.",
			})
		}}
}

// spawnSubagent creates the hidden conversation and queued run in one
// transaction, enforcing the per-Bot concurrency cap inside it.
func (s *Store) spawnSubagent(c Conversation, parent Run, brief, title, model string, tools []string, timeoutSecs int) (Run, error) {
	if brief == "" {
		return Run{}, taskRefusal("subagent_brief_required", "spawn_subagent needs a task brief.")
	}
	if len([]rune(brief)) > subagentBriefMaxRune {
		return Run{}, taskRefusal("subagent_brief_too_long", fmt.Sprintf("A subagent brief holds at most %d characters.", subagentBriefMaxRune))
	}
	if timeoutSecs == 0 {
		timeoutSecs = subagentDefaultSecs
	}
	if timeoutSecs < 60 || timeoutSecs > subagentMaxSecs {
		return Run{}, taskRefusal("subagent_timeout_range", fmt.Sprintf("timeout_seconds is 60 to %d.", subagentMaxSecs))
	}
	allow := []string{}
	seen := map[string]bool{}
	for _, name := range tools {
		if name = strings.TrimSpace(name); name != "" && !seen[name] {
			seen[name] = true
			allow = append(allow, name)
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	var parentStatus, parentConv string
	if err = tx.QueryRow(`SELECT status,conversation_id FROM runs WHERE id=?`, parent.ID).Scan(&parentStatus, &parentConv); err != nil {
		return Run{}, err
	}
	if parentStatus != "running" || parentConv != c.ID {
		return Run{}, taskRefusal("subagent_parent_inactive", "Only a running turn can spawn a subagent.")
	}
	var active int
	if err = tx.QueryRow(`SELECT COUNT(*) FROM runs WHERE bot_id=? AND kind=? AND status IN ('queued','running','waiting')`, parent.BotID, runKindSubagent).Scan(&active); err != nil {
		return Run{}, err
	}
	if active >= maxSubagentsPerBot {
		return Run{}, taskRefusal("subagent_concurrency_limit", fmt.Sprintf("At most %d subagents run at once. Wait for one to return before spawning more.", maxSubagentsPerBot))
	}
	if model == "" {
		if err = tx.QueryRow(`SELECT model FROM bots WHERE id=?`, parent.BotID).Scan(&model); err != nil {
			return Run{}, err
		}
	}
	t := now()
	traceID := newID()
	if _, err = tx.Exec(`INSERT INTO conversations(id,kind,name,updated_at,user_visible) VALUES(?,?,?,?,0)`, traceID, "group", "", t); err != nil {
		return Run{}, err
	}
	if _, err = tx.Exec(`INSERT INTO members(conversation_id,bot_id) VALUES(?,?)`, traceID, parent.BotID); err != nil {
		return Run{}, err
	}
	childID := newID()
	notice := &HandoffNotice{Type: "subagent", FromBotID: parent.BotID, ToBotID: parent.BotID, TargetConversationID: traceID, TargetRunID: childID, TargetBotIDs: []string{parent.BotID}}
	noticeData, _ := json.Marshal(notice)
	var seq int64
	if err = tx.QueryRow(nextMessageSeqSQL, traceID, traceID, streamDraftActive).Scan(&seq); err != nil {
		return Run{}, err
	}
	head := brief
	if title != "" {
		head = title + "\n\n" + brief
	}
	trigger := Message{ID: newID(), ConversationID: traceID, Seq: seq, Role: "assistant", Kind: "notice", SenderBotID: parent.BotID, RunID: childID, Content: "Subagent task (volatile, result returns to the spawning conversation):\n\n" + head, Notice: notice, CreatedAt: t}
	if _, err = tx.Exec(`INSERT INTO messages(id,conversation_id,seq,role,kind,sender_bot_id,run_id,content,notice_data,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, trigger.ID, traceID, seq, trigger.Role, trigger.Kind, parent.BotID, childID, trigger.Content, string(noticeData), t); err != nil {
		return Run{}, err
	}
	child := Run{ID: childID, ConversationID: traceID, BotID: parent.BotID, Status: "queued", ParentRunID: parent.ID, Model: model, Kind: runKindSubagent, OriginConversationID: c.ID, TriggerMessageID: trigger.ID, QueueSeq: 1, CreatedAt: t, UpdatedAt: t}
	if _, err = tx.Exec(`INSERT INTO runs(id,conversation_id,bot_id,status,error,parent_run_id,handoff_count,model,kind,origin_conversation_id,trigger_message_id,queue_seq,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, child.ID, traceID, child.BotID, child.Status, nil, parent.ID, 0, model, runKindSubagent, c.ID, trigger.ID, 1, t, t); err != nil {
		return Run{}, err
	}
	allowJSON, _ := json.Marshal(allow)
	deadline := time.Now().Add(time.Duration(timeoutSecs) * time.Second).UTC().Format(storedTimeLayout)
	if _, err = tx.Exec(`INSERT INTO subagent_runs(run_id,parent_run_id,origin_conversation_id,title,tool_allowlist,deadline_at,created_at) VALUES(?,?,?,?,?,?,?)`, child.ID, parent.ID, c.ID, title, string(allowJSON), deadline, t); err != nil {
		return Run{}, err
	}
	for _, item := range []struct {
		conv, typ string
		value     any
	}{{traceID, "message", trigger}, {traceID, "run", child}} {
		b, _ := json.Marshal(item.value)
		if _, err = tx.Exec(`INSERT INTO events(conversation_id,type,data,created_at) VALUES(?,?,?,?)`, item.conv, item.typ, string(b), t); err != nil {
			return Run{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return Run{}, err
	}
	return child, nil
}

// subagentSpec reads the stored allowlist and deadline of a subagent run.
func (s *Store) subagentSpec(runID string) (allow []string, deadline time.Time, ok bool) {
	var raw, at string
	if err := s.db.QueryRow(`SELECT tool_allowlist,deadline_at FROM subagent_runs WHERE run_id=?`, runID).Scan(&raw, &at); err != nil {
		return nil, time.Time{}, false
	}
	_ = json.Unmarshal([]byte(raw), &allow)
	deadline, _ = time.Parse(storedTimeLayout, at)
	return allow, deadline, true
}

// filterSubagentTools applies the leaf rule and the optional allowlist.
func filterSubagentTools(tools []Tool, allow []string) []Tool {
	allowed := map[string]bool{}
	for _, name := range allow {
		allowed[name] = true
	}
	out := tools[:0]
	for _, tool := range tools {
		if tool.Name == "spawn_subagent" || tool.Name == "delegate" {
			continue
		}
		if len(allow) > 0 && !allowed[tool.Name] {
			continue
		}
		out = append(out, tool)
	}
	return out
}
