package app

// Message bus, second slice: bot-to-bot messages share the person's ingress.
// A member Bot that is already working in this conversation takes the message
// as pinned inbox input to its running turn instead of a parallel run; when
// that turn ends, the sender is woken with a recap of the outcome.

import (
	"database/sql"
	"fmt"
	"strings"
)

// addBotSteerRowTx pins a member message to the recipient's running turn.
// The anchor is the visible group message; its sender is the recap target.
func addBotSteerRowTx(tx *sql.Tx, conv, bot, runID string, m Message, brief string) (string, error) {
	id := newID()
	_, err := tx.Exec(`INSERT INTO bot_inbox(id,bot_id,conversation_id,kind,body,wakes,needs_reply,priority,parent_run,anchor,created_at)
 VALUES(?,?,?,?,?,0,1,0,?,?,?)`, id, bot, conv, inboxBotMessage, trimRunes(brief, 1200), runID, m.ID, now())
	return id, err
}

// recapBotSteersTx runs inside the transaction that ends a run. Every member
// message the run read earns its sender one waking task_result recap: the
// turn that took the guidance has ended, with its final answer excerpt.
func recapBotSteersTx(tx *sql.Tx, runID, endStatus string) error {
	rows, err := tx.Query(`SELECT DISTINCT m.sender_bot_id, i.conversation_id, i.bot_id
		FROM bot_inbox i JOIN messages m ON m.id=i.anchor
		WHERE i.kind='bot_message' AND i.consumed_by_run=? AND i.drained=1 AND m.sender_bot_id<>''`, runID)
	if err != nil {
		return err
	}
	type target struct{ sender, conv, bot string }
	var targets []target
	for rows.Next() {
		var t target
		if err = rows.Scan(&t.sender, &t.conv, &t.bot); err != nil {
			rows.Close()
			return err
		}
		targets = append(targets, t)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(targets) == 0 {
		return nil
	}
	var answer string
	_ = tx.QueryRow(`SELECT content FROM messages WHERE run_id=? AND role='assistant' AND kind IN ('','forward_result','bot_result') ORDER BY seq DESC LIMIT 1`, runID).Scan(&answer)
	for _, t := range targets {
		var botName string
		_ = tx.QueryRow(`SELECT name FROM bots WHERE id=?`, t.bot).Scan(&botName)
		if botName == "" {
			botName = t.bot
		}
		body := fmt.Sprintf("%s's turn that took your message has ended (%s).", botName, endStatus)
		if excerpt := strings.TrimSpace(trimRunes(answer, 600)); excerpt != "" {
			body += " Its final answer: " + excerpt
		}
		if _, err = tx.Exec(`INSERT INTO bot_inbox(id,bot_id,conversation_id,kind,body,wakes,needs_reply,priority,created_at)
			VALUES(?,?,?,?,?,1,0,0,?)`, newID(), t.sender, t.conv, inboxTaskResult, body, now()); err != nil {
			return err
		}
	}
	return nil
}
