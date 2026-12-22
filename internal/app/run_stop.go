package app

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

// runs.status is the durable cancellation fence. This separate projection
// tracks cleanup without making a cancelled run runnable again. Clean stops
// leave no row. Only HTTP Stop has an executor/desktop to wait for.
func migrateRunStops(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS run_stops(
		run_id TEXT PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
		pending INTEGER NOT NULL,
		uncertain INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS run_stops_pending ON run_stops(run_id) WHERE pending=1`)
	return err
}

type stopBatch map[string]Question

type runStop struct {
	parked    bool
	uncertain bool
}

// Keep earlier receipts intact. Only a call admitted for dispatch could
// have changed the world; a parked approval hasn't admitted that operation.
func (stop *runStop) classify(a *ToolActivity) {
	if a.Outcome == nil {
		var o tooloutcome.Outcome
		switch {
		case a.Status == "queued" || stop.parked:
			o = tooloutcome.New(tooloutcome.Permanent, "user_stop_skipped", "not_executed", "Stopped before dispatch.", "stop")
		case stopObservation(*a):
			o = tooloutcome.New(tooloutcome.Permanent, "user_stop_read", "no_side_effects", "Stopped during a read-only operation.", "stop")
		default:
			o = tooloutcome.New(tooloutcome.Uncertain, "user_stop_effect", "unknown", "Stopped during execution. Verify the target state before attempting this action again.", "verify_effect")
		}
		a.Outcome = &o
	}
	if a.Outcome.Certainty == "unknown" {
		stop.uncertain = true
	}
}

// A snapshot can also write a file. Treat an unparseable capture or
// one with save_to conservatively even when its primary action only reads.
func stopObservation(a ToolActivity) bool {
	switch a.Name {
	case "ask_user_question", "request_approval", "request_takeover":
		return true
	case "computer_browser", "computer_desktop":
		var args struct {
			SaveTo string `json:"save_to"`
		}
		if a.Truncated || json.Unmarshal([]byte(a.Arguments), &args) != nil || args.SaveTo != "" {
			return false
		}
	}
	return !mcpUncertainEffectActivity(a)
}

// Collect the question before the terminal trigger removes the wait. All
// activity transitions and their events commit with cancellation.
func (stops stopBatch) prepare(tx *sql.Tx, id string) error {
	var stop runStop
	var running bool
	var q Question
	err := tx.QueryRow(`SELECT r.status='running', r.bot_id, w.run_id IS NOT NULL,
		COALESCE((SELECT q.id FROM questions q WHERE q.run_id=r.id AND q.type='takeover'
			AND (q.status='pending' OR q.id=w.question_id) LIMIT 1),'')
		FROM runs r LEFT JOIN run_input_waits w ON w.run_id=r.id AND w.state='waiting'
		WHERE r.id=?`, id).Scan(&running, &q.BotID, &stop.parked, &q.ID)
	if err != nil {
		return err
	}
	if err = interruptActivitiesTx(tx, id, now(), &stop); err != nil {
		return err
	}
	pending := stops != nil && (running || q.ID != "")
	if pending {
		q.Type = questionTakeover
		stops[id] = q
	}
	if pending || stop.uncertain {
		_, err = tx.Exec(`INSERT INTO run_stops(run_id,pending,uncertain) VALUES(?,?,?)`, id, pending, stop.uncertain)
	}
	return err
}

const stopCleanupTimeout = 5 * time.Second

// The executor unregisters after dropping its computer leases. Both the
// registration check and removal hold mu, so a concurrent exit cannot be
// missed. A timeout never releases a lease for an unresponsive executor.
func (s *Server) unregisterExecutor(id string) {
	s.mu.Lock()
	delete(s.runs, id)
	released := s.onRunRelease[id]
	delete(s.onRunRelease, id)
	s.mu.Unlock()
	if released != nil {
		released()
	}
}

func (s *Server) finishStops(stops stopBatch) {
	for id, q := range stops {
		timer := time.AfterFunc(stopCleanupTimeout, func() { s.finishStop(id, true) })
		released := func() {
			if timer.Stop() {
				s.finishStop(id, false)
			}
		}
		afterHold := func() {
			s.mu.Lock()
			if s.runs[id] != nil {
				if s.onRunRelease == nil {
					s.onRunRelease = make(map[string]func())
				}
				s.onRunRelease[id] = released
				s.mu.Unlock()
				return
			}
			s.mu.Unlock()
			released()
		}
		if q.ID == "" {
			afterHold()
		} else {
			// A parked takeover may have a live human control but no executor.
			// Do not block the HTTP response on a slow guest release.
			go func() {
				if !s.endHandoverControl(q) {
					if timer.Stop() {
						s.finishStop(id, true)
					}
					return
				}
				afterHold()
			}()
		}
	}
}

func (s *Server) finishStop(id string, unconfirmed bool) {
	tx, err := s.store.db.Begin()
	if err == nil {
		defer tx.Rollback()
		err = settleStopTx(tx, id, unconfirmed)
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		log.Printf("[run] could not settle stop %s: %v", id, err)
	}
}

// Exactly one terminal update, even when the timeout races with cleanup.
// A timeout never asserts that an unresponsive executor has released a hold.
func settleStopTx(tx *sql.Tx, id string, unconfirmed bool) error {
	var uncertain bool
	err := tx.QueryRow(`SELECT uncertain FROM run_stops WHERE run_id=? AND pending=1`, id).Scan(&uncertain)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if uncertain || unconfirmed {
		_, err = tx.Exec(`UPDATE run_stops SET pending=0,uncertain=1 WHERE run_id=?`, id)
	} else {
		_, err = tx.Exec(`DELETE FROM run_stops WHERE run_id=?`, id)
	}
	if err != nil {
		return err
	}
	t := now()
	if _, err = tx.Exec(`UPDATE runs SET updated_at=? WHERE id=? AND status='cancelled'`, t, id); err != nil {
		return err
	}
	r, err := scanRunWithOrigin(tx.QueryRow(`SELECT `+runPageColumns+` FROM runs WHERE id=?`, id))
	if err != nil {
		return err
	}
	return insertRecoveryEvent(tx, r.ConversationID, "run", r, t)
}

// The previous process has exited. Keep any unconfirmed effect, and never
// replay the cancelled work or leave a reconnecting client waiting for it.
func settleRestartedStopsTx(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT run_id FROM run_stops WHERE pending=1`)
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
		if err = settleStopTx(tx, id, false); err != nil {
			return err
		}
	}
	return nil
}
