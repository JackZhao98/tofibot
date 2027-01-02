package app

import (
	"sync"

	"github.com/JackZhao98/tofibot/internal/runtime"
	"github.com/JackZhao98/tofibot/internal/saystream"
)

// messageStreamer routes the fragments of say calls to the run's draft. Calls are
// tracked by their index within one model response; the first fragment of a
// call carries its ID and name.
type messageStreamer struct {
	mu    sync.Mutex
	calls map[int]*messageStreamCall
	state *messageRunState
	// toolWork: this model response already holds a call that may arm the
	// completion review, so a send_message(answer) in it may be refused once.
	toolWork bool
}

type messageStreamCall struct {
	id      string
	dec     saystream.Decoder
	started bool
	// held: the answer may still be sent back for review, so its text is not
	// streamed. If no review follows, the answer is shown whole instead.
	held bool
	// pendingHold: the answer may be sent back if its outcome says work is
	// left undone; it streams only once the outcome is known to be finished.
	pendingHold bool
}

func newMessageStreamer(state *messageRunState) *messageStreamer {
	return &messageStreamer{calls: map[int]*messageStreamCall{}, state: state}
}

// Delta consumes one provider tool-call fragment. The draft is touched only
// after the streamer's own lock is released: starting a say call can reset a
// draft kept for review, which resets this streamer too.
func (st *messageStreamer) Delta(d runtime.ToolCallDelta) {
	callID, text, begin := func() (string, string, bool) {
		st.mu.Lock()
		defer st.mu.Unlock()
		if d.ID != "" || d.Name != "" {
			if isSendMessageTool(d.Name) {
				st.calls[d.Index] = &messageStreamCall{id: d.ID}
			} else {
				delete(st.calls, d.Index)
				if completionReviewTool(d.Name) {
					st.toolWork = true
				}
			}
		}
		call := st.calls[d.Index]
		if call == nil || d.Arguments == "" || call.id == "" {
			return "", "", false
		}
		text := call.dec.Feed(d.Arguments)
		begin := false
		if !call.started {
			purpose, known := call.dec.Purpose()
			if !known {
				return "", "", false
			}
			call.pendingHold = purpose == messageAnswer && st.state.pendingOwed()
			call.held = st.toolWork || st.state.reviewOwed() || (purpose == messageAnswer && (st.state.gradeIsOwed() || st.state.holdAnswers))
			if call.pendingHold && !call.held {
				if _, outKnown := call.dec.Outcome(); !outKnown && text == "" {
					// Nothing is shown yet and the outcome is still to come: wait.
					return "", "", false
				}
			}
			call.started, begin = true, true
		}
		if call.pendingHold && !call.held {
			// An answer that may be sent back for leaving work undone streams
			// only once its outcome says the work is finished; text arriving
			// before the outcome is known is held as well.
			outcome, known := call.dec.Outcome()
			if !known || outcome == messageOutcomePending || outcome == messageOutcomeDelegated {
				call.held = true
			}
		}
		if call.held {
			return "", "", false
		}
		return call.id, text, begin
	}()
	if callID == "" {
		return
	}
	if begin {
		st.state.begin(callID)
	}
	st.state.write(callID, text)
}

// Reset drops decoder state when the model call is retried or steered.
func (st *messageStreamer) Reset() {
	st.mu.Lock()
	st.calls = map[int]*messageStreamCall{}
	st.toolWork = false
	st.mu.Unlock()

	// A replacement request may reuse a tool call ID. The old draft no
	// longer exists, so a whole-response replacement must write its text.
	st.state.mu.Lock()
	st.state.owner = ""
	st.state.mu.Unlock()
}
