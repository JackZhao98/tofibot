package runtime

import (
	"context"
	"log"

	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

// Hooks run synchronously. Implementations must return promptly, observe
// cancellation and leave durable state changes to the owning callbacks.
type Hooks struct {
	// BeforeTool sees the complete, validated arguments that will be sent
	// to a local executor, after identity resolution and recovery checks.
	// Return a typed not_executed refusal for model-visible guidance. Other
	// errors and panics fail closed without exposing their text.
	BeforeTool func(context.Context, ToolEvent) error
	// AfterTool observes a bounded copy of each recorded terminal event,
	// including refusals, stale batch skips and provider-side web activity.
	// Provider-side actions have already happened when they are reported.
	AfterTool func(context.Context, ToolEvent)
	// OnFinish observes the engine result, including errors and EndTurn.
	// A durable input suspension is still open until the run resumes.
	OnFinish func(context.Context, Result, error)
}

func (h *Hooks) beforeTool(ctx context.Context, event ToolEvent) (err error) {
	denied := func() error {
		return tooloutcome.New(tooloutcome.Denied, "tool_hook_blocked", "not_executed",
			"A run policy blocked this call before execution. Do not repeat it.", "explain_blocker").Err()
	}
	defer func() {
		if recover() != nil {
			log.Print("[run] BeforeTool hook panicked, dispatch denied")
			err = denied()
		}
	}()
	if err := h.BeforeTool(ctx, event); err != nil {
		if o, ok := tooloutcome.FromError(err); ok && o.Version == 1 && o.Code != "" && o.NextAction != "" &&
			o.Certainty == "not_executed" && (o.Status == tooloutcome.Denied || o.Status == tooloutcome.Permanent || o.Status == tooloutcome.Validation) {
			return o.Err()
		}
		return denied()
	}
	return ctx.Err()
}

func recoverObserver(name string) {
	if recover() != nil {
		log.Printf("[run] %s hook panicked", name)
	}
}

func (h *Hooks) afterTool(ctx context.Context, event ToolEvent) {
	defer recoverObserver("AfterTool")
	// Outcome includes nested maps and pointers shared with the recovery
	// ledger. Even a misbehaving observer must not be able to edit it.
	if event.Outcome != nil {
		event.Outcome = tooloutcome.Parse(event.Outcome.JSON())
	}
	h.AfterTool(ctx, event)
}

func (h *Hooks) finish(ctx context.Context, result Result, err error) {
	defer recoverObserver("OnFinish")
	h.OnFinish(ctx, result, err)
}
