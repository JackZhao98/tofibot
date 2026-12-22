package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/JackZhao98/tofibot/internal/provider"
	"github.com/JackZhao98/tofibot/internal/runtime"
)

// Read complete messages, never the short inbox preview. A receipt belongs
// only to the Bot and run that actually consumed it. A continuation has its
// own trigger and cannot inherit these grants from another run.
type reviewSteer struct {
	ID   string `json:"message_id"`
	Seq  int64  `json:"seq"`
	Text string `json:"text"`
}

func readReviewSteers(db reviewQuerier, r Run) ([]reviewSteer, error) {
	rows, err := db.Query(`SELECT m.id, m.seq, m.content, `+mcpMessageProvenanceSQL+`,
		EXISTS(SELECT 1 FROM attachment_messages am WHERE am.message_id=m.id)
		FROM bot_inbox i LEFT JOIN messages m ON m.id=i.anchor AND m.conversation_id=i.conversation_id
			AND m.role='user' AND COALESCE(m.sender_bot_id,'')='' AND COALESCE(m.kind,'') IN ('','user_message')
		WHERE i.kind='user_message' AND i.bot_id=? AND i.conversation_id=? AND i.parent_run=?
			AND i.consumed_by_run=? AND i.consumed_at<>'' AND i.drained=1
		ORDER BY m.seq LIMIT ?`, r.BotID, r.ConversationID, r.ID, r.ID, maxInjectionsPerRun+1)
	if err != nil {
		return nil, mcpContextFail(mcpContextMessagesQuery)
	}
	defer rows.Close()
	var updates []reviewSteer
	for rows.Next() {
		var m reviewSteer
		var source string
		var attached bool
		if err := rows.Scan(&m.ID, &m.Seq, &m.Text, &source, &attached); err != nil {
			return nil, mcpContextFail(mcpContextMessagesScan)
		}
		if source != mcpHostUserIngress {
			return nil, mcpContextFail(mcpContextIntentProvenance)
		}
		if attached {
			return nil, mcpContextFail(mcpContextNonText)
		}
		if len(updates) >= maxInjectionsPerRun || !validReviewText(m.Text) {
			return nil, mcpContextFail(mcpContextIntentInvalid)
		}
		updates = append(updates, m)
	}
	if rows.Err() != nil {
		return nil, mcpContextFail(mcpContextMessagesIteration)
	}
	return updates, nil
}

// Promote only messages present in BOTH the bounded conversation snapshot
// and this run's delivery receipts. A racing arrival cannot grant anything.
// The full text replaces the preview in the digest and the reviewer input.
func bindReviewSteers(db reviewQuerier, r Run, x *mcpReviewContext) error {
	read, err := readReviewSteers(db, r)
	if err != nil {
		return err
	}
	if len(read) == 0 {
		return nil
	}
	remaining := x.LaterUserMessages[:0]
	for _, m := range x.LaterUserMessages {
		idx := slices.IndexFunc(read, func(u reviewSteer) bool {
			return u.ID == m.ID && u.Seq == m.Seq && m.Source == mcpHostUserIngress
		})
		if idx < 0 {
			remaining = append(remaining, m)
			continue
		}
		x.ReadSteers = append(x.ReadSteers, read[idx])
	}
	x.LaterUserMessages = remaining
	return nil
}

func validReviewText(text string) bool {
	return strings.TrimSpace(text) != "" && utf8.ValidString(text) && utf8.RuneCountInString(text) <= mcpEvidenceIntentRunes
}

// Bind a review to the original person and updates already read by this
// execution. Never promote a Bot reply, an imported role, or an inbox preview.
type actionAuthorization struct {
	request string
	updates []reviewSteer
}

func (s *Store) actionAuthorization(r Run) (actionAuthorization, bool) {
	var a actionAuthorization
	var source string
	err := s.db.QueryRow(`SELECT m.content,`+mcpMessageProvenanceSQL+` FROM messages m
		JOIN runs r ON r.trigger_message_id=m.id AND r.conversation_id=m.conversation_id
		WHERE r.id=? AND r.bot_id=? AND r.conversation_id=? AND m.id=?
		AND m.role='user' AND COALESCE(m.kind,'') IN ('','user_message') AND COALESCE(m.sender_bot_id,'')=''`,
		r.ID, r.BotID, r.ConversationID, r.TriggerMessageID).Scan(&a.request, &source)
	if err != nil || source != mcpHostUserIngress || !validReviewText(a.request) {
		return actionAuthorization{}, false
	}
	a.updates, err = readReviewSteers(s.db, r)
	return a, err == nil
}

func (a actionAuthorization) matches(other actionAuthorization) bool {
	return a.request == other.request && slices.Equal(a.updates, other.updates)
}

// A malformed verdict falls back to the existing approval card. Never
// extract an allow from surrounding prose or let a duplicate key win.
func parseActionVerdict(resp *provider.ChatResponse) (string, string, bool) {
	if resp == nil || len(resp.ToolCalls) > 0 || len(resp.Content) > 4096 || !utf8.ValidString(resp.Content) {
		return "", "", false
	}
	content, _ := stripReviewCodeFence(resp.Content)
	var decision, reason string
	if !decodeReviewFields([]byte(content), map[string]any{"decision": &decision, "reason": &reason}) {
		return "", "", false
	}
	return decision, strings.TrimSpace(reason), decision == "allow" || decision == "confirm"
}

// JSON struct decoding accepts duplicate fields, case aliases and null for
// scalar values. None may override a reviewer restriction or hide a charge.
func decodeReviewFields(raw []byte, fields map[string]any) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	for dec.More() {
		k, err := dec.Token()
		key, ok := k.(string)
		if err != nil || !ok || fields[key] == nil {
			return false
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil || string(value) == "null" || json.Unmarshal(value, fields[key]) != nil {
			return false
		}
		delete(fields, key)
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('}') {
		return false
	}
	_, err := dec.Token()
	return err == io.EOF
}

// Review has no external effect. Let steering end only this wait, then
// recheck durable input before allowing a tool to dispatch.
func (s *Server) reviewBeforeDispatch(ctx context.Context, a actionReview) (bool, string) {
	wake := runtime.ToolWaitSignal(ctx)
	if wake == nil {
		return s.reviewAction(ctx, a)
	}
	reviewCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-wake:
			cancel()
		case <-reviewCtx.Done():
		}
	}()
	return s.reviewAction(reviewCtx, a)
}
