package app

// The approval queue is the cross-conversation view of pending approval
// cards. Cards themselves already persist in the questions table (action,
// target, impact, run, expiry) and expiry already recovers the run instead
// of killing it; what was missing is the "you were away" surface: one list
// of everything waiting on the person, a batch decision endpoint, and a
// recap of what expired or was decided while they were gone.

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

const approvalQueueCap = 200

// ApprovalQueue is the queue payload: pending cards oldest first (the order
// a person should clear them), plus a recap of settled approvals since the
// caller's watermark.
type ApprovalQueue struct {
	Pending []QuestionCard   `json:"pending"`
	Recap   ApprovalQueueRecap `json:"recap"`
}

type ApprovalQueueRecap struct {
	Since    string         `json:"since,omitempty"`
	Expired  []QuestionCard `json:"expired"`
	Approved int            `json:"approved"`
	Denied   int            `json:"denied"`
}

// ListApprovalQueue returns every pending approval across conversations and,
// when since is set, the approvals that expired or were decided after it.
func (s *Store) ListApprovalQueue(since string) (ApprovalQueue, error) {
	out := ApprovalQueue{Pending: []QuestionCard{}, Recap: ApprovalQueueRecap{Since: since, Expired: []QuestionCard{}}}
	rows, err := s.db.Query(`SELECT `+questionColumns+` FROM questions WHERE type=? AND status=? ORDER BY created_at ASC,id ASC LIMIT ?`, questionApproval, questionPending, approvalQueueCap)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		q, e := scanQuestion(rows)
		if e != nil {
			rows.Close()
			return out, e
		}
		out.Pending = append(out.Pending, q.Card())
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	if since == "" {
		return out, nil
	}
	rows, err = s.db.Query(`SELECT `+questionColumns+` FROM questions WHERE type=? AND status IN (?,?) AND updated_at>=? ORDER BY updated_at DESC,id DESC LIMIT ?`, questionApproval, questionExpired, questionAnswered, since, approvalQueueCap)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		q, e := scanQuestion(rows)
		if e != nil {
			return out, e
		}
		switch {
		case q.Status == questionExpired:
			out.Recap.Expired = append(out.Recap.Expired, q.Compact())
		case string(q.Answer) == "true":
			out.Recap.Approved++
		case string(q.Answer) == "false":
			out.Recap.Denied++
		}
	}
	return out, rows.Err()
}

type approvalBatchDecision struct {
	QuestionID string `json:"question_id"`
	Value      *bool  `json:"value"`
}

type approvalBatchResult struct {
	QuestionID string        `json:"question_id"`
	OK         bool          `json:"ok"`
	Question   *QuestionCard `json:"question,omitempty"`
	Error      string        `json:"error,omitempty"`
}

// routeApprovalQueue serves GET /api/approvals/queue and
// POST /api/approvals/batch. Batch decisions go through the same
// AnswerQuestion path as a single card, one result per decision, so a
// stale card never blocks the rest of the batch.
func (s *Server) routeApprovalQueue(w http.ResponseWriter, r *http.Request, p string) bool {
	if p != "approvals/queue" && p != "approvals/batch" {
		return false
	}
	if p == "approvals/queue" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
			return true
		}
		since := strings.TrimSpace(r.URL.Query().Get("since"))
		if since != "" {
			t, e := time.Parse(time.RFC3339Nano, since)
			if e != nil {
				writeErr(w, 400, "invalid_request", "since must be an RFC 3339 time")
				return true
			}
			since = stampTime(t.Add(-2 * time.Second))
		}
		queue, err := s.store.ListApprovalQueue(since)
		if err != nil {
			writeErr(w, 500, "storage", err.Error())
			return true
		}
		writeJSON(w, 200, queue)
		return true
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "use POST")
		return true
	}
	var body struct {
		Decisions []approvalBatchDecision `json:"decisions"`
	}
	if err := decodeQuestionAnswer(r, &body); err != nil || len(body.Decisions) == 0 || len(body.Decisions) > approvalQueueCap {
		writeErr(w, 400, "invalid_request", "decisions must contain 1-200 entries")
		return true
	}
	results := make([]approvalBatchResult, 0, len(body.Decisions))
	for _, d := range body.Decisions {
		res := approvalBatchResult{QuestionID: d.QuestionID}
		q, err := s.store.GetQuestion(d.QuestionID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			res.Error = "not_found"
		case err != nil:
			res.Error = "storage"
		case q.Type != questionApproval:
			res.Error = "not_an_approval"
		case d.Value == nil:
			res.Error = "value_required"
		default:
			answered, _, aerr := s.store.AnswerQuestion(d.QuestionID, "human", *d.Value)
			if aerr != nil {
				res.Error = aerr.Error()
				break
			}
			card := answered.Card()
			res.OK, res.Question = true, &card
			_, _ = s.store.Event(answered.ConversationID, "question", card)
			s.startConversationWorker(answered.ConversationID)
		}
		results = append(results, res)
	}
	writeJSON(w, 200, map[string]any{"results": results})
	return true
}

