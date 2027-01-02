package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/JackZhao98/tofibot/internal/agent"
	"github.com/JackZhao98/tofibot/internal/models"
	"github.com/JackZhao98/tofibot/internal/provider"
	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

const (
	defaultToolCallsBetweenReports = 15
	defaultMaxDuration             = 3 * time.Minute
	continuationVersion            = 1
)

// SystemPromptOverheadRunes is the fixed agent suffix added by this runtime.
// App runs use ExtraTools and lazy extension discovery, not SkillTools/preloads.
// Keep the provider-request regression test in sync if that configuration changes.
func SystemPromptOverheadRunes() int {
	return len([]rune(agent.ProgressReportPrompt(defaultToolCallsBetweenReports)))
}

// SystemPromptSuffix is the exact text the agent loop appends to Request.System
// for a run with or without tools, so "view context" can show the whole system
// prompt. Keep it in step with the reports value chosen in Run.
func SystemPromptSuffix(structured, hasTools bool) string {
	if !hasTools {
		return ""
	}
	if structured {
		return agent.StructuredReportPrompt(defaultToolCallsBetweenReports)
	}
	return agent.ProgressReportPrompt(defaultToolCallsBetweenReports)
}

// StructuredPromptOverheadRunes is the same suffix for a run that follows the
// Message protocol. It is shorter than SystemPromptOverheadRunes, which therefore
// remains a valid reservation for both.
func StructuredPromptOverheadRunes() int {
	return len([]rune(agent.StructuredReportPrompt(defaultToolCallsBetweenReports)))
}

type continuationEnvelope struct {
	Version int                 `json:"version"`
	RunID   string              `json:"run_id"`
	BotID   string              `json:"bot_id"`
	Model   string              `json:"model"`
	Agent   *agent.Continuation `json:"agent"`
}

func decodeContinuation(raw json.RawMessage, req Request, model string) (*agent.Continuation, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, nil
	}
	var checkpoint continuationEnvelope
	if err := json.Unmarshal(raw, &checkpoint); err != nil {
		return nil, fmt.Errorf("decode runtime continuation: %w", err)
	}
	if checkpoint.Version != continuationVersion {
		return nil, fmt.Errorf("unsupported runtime continuation version %d", checkpoint.Version)
	}
	if strings.TrimSpace(req.RunID) == "" || checkpoint.RunID != req.RunID {
		return nil, errors.New("runtime continuation run identity does not match request")
	}
	if checkpoint.BotID != req.BotID {
		return nil, errors.New("runtime continuation bot identity does not match request")
	}
	if checkpoint.Model != model {
		return nil, errors.New("runtime continuation model does not match request")
	}
	if err := agent.ValidateContinuation(checkpoint.Agent); err != nil {
		return nil, fmt.Errorf("invalid runtime continuation: %w", err)
	}
	return checkpoint.Agent, nil
}

// checkpointHook adapts the agent's boundary snapshot to the caller's opaque
// durable form. It is nil when the caller stores no checkpoints.
func checkpointHook(req Request, model string) func(string, *agent.Continuation) error {
	if req.OnCheckpoint == nil {
		return nil
	}
	return func(kind string, c *agent.Continuation) error {
		raw, err := encodeContinuation(req, model, c)
		if err != nil {
			// An inconsistent snapshot is a bug here, not a reason to fail the
			// user's run. Say so loudly and tell the store to drop its older
			// checkpoint: resuming from a stale boundary could repeat later work.
			log.Printf("[run] %s checkpoint for %s is not valid and was discarded: %v", kind, req.RunID, err)
			return req.OnCheckpoint(kind, nil)
		}
		return req.OnCheckpoint(kind, raw)
	}
}

func encodeContinuation(req Request, model string, continuation *agent.Continuation) (json.RawMessage, error) {
	if err := agent.ValidateContinuation(continuation); err != nil {
		return nil, fmt.Errorf("invalid suspension continuation: %w", err)
	}
	checkpoint, err := json.Marshal(continuationEnvelope{
		Version: continuationVersion,
		RunID:   req.RunID,
		BotID:   req.BotID,
		Model:   model,
		Agent:   continuation,
	})
	if err != nil {
		return nil, fmt.Errorf("encode runtime continuation: %w", err)
	}
	return checkpoint, nil
}

// RenewContinuationQuestion changes only the backend-owned rendezvous ID.
// The provider transcript and tool call remain unchanged; no action is replayed.
func RenewContinuationQuestion(raw json.RawMessage, oldID, newID string) (json.RawMessage, error) {
	var c continuationEnvelope
	if json.Unmarshal(raw, &c) != nil || c.Version != continuationVersion || c.Agent == nil || c.Agent.QuestionID != oldID || strings.TrimSpace(newID) == "" {
		return nil, errors.New("invalid approval renewal checkpoint")
	}
	if err := agent.ValidateContinuation(c.Agent); err != nil {
		return nil, err
	}
	c.Agent.QuestionID = newID
	return json.Marshal(c)
}

type engine struct {
	provider   provider.Provider
	config     Config
	model      string
	credential func(context.Context) (string, error)
}

type toolCallIDContextKey struct{}

// WithToolCallID binds the provider call id a built-in tool executes under.
func WithToolCallID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, toolCallIDContextKey{}, id)
}

// ActivateTools declares the named Deferred tools of the running engine to
// the model from its next call on, and returns the names it activated. It is a
// no-op outside an engine.
func ActivateTools(ctx context.Context, names ...string) []string {
	return agent.ActivateTools(ctx, names...)
}

// ToolWaitSignal closes on verified steering. Only select on it during
// waits before dispatch. Running actions keep their original context.
func ToolWaitSignal(ctx context.Context) <-chan struct{} {
	return agent.ToolWaitSignal(ctx)
}

// ToolWaitYielded records an unexecuted call just like its skipped siblings.
func ToolWaitYielded() error {
	return tooloutcome.New(tooloutcome.Permanent, "batch_skipped", "not_executed",
		"New input arrived while waiting. Nothing was dispatched. Reassess the request before continuing.", "replan_after_input").Err()
}

type endTurnContextKey struct{}

// EndTurn asks the loop to stop once the executing tool's result is recorded.
// It is a no-op when the tool runs outside an engine (for example in a test
// that calls the tool directly).
func EndTurn(ctx context.Context) {
	if f, ok := ctx.Value(endTurnContextKey{}).(func()); ok && f != nil {
		f()
	}
}

// ToolCallID identifies the provider call currently executing a built-in tool.
func ToolCallID(ctx context.Context) string {
	id, _ := ctx.Value(toolCallIDContextKey{}).(string)
	return id
}

// New creates the production agent-loop adapter. It never creates a fake or
// echo provider. Local providers are allowed to omit a key only when the
// provider/base URL explicitly identifies a local endpoint.
func New(cfg Config) (Engine, error) {
	if cfg.Resolve != nil {
		return &engine{config: cfg, model: strings.TrimSpace(cfg.Model)}, nil
	}
	providerName := strings.TrimSpace(cfg.Provider)
	if providerName == "" {
		return nil, errors.New("model provider is not configured")
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, errors.New("model is not configured")
	}
	if cfg.APIKey == "" && cfg.Credential == nil && !isExplicitLocalProvider(providerName, cfg.BaseURL) {
		return nil, fmt.Errorf("API key is required for remote provider %q", providerName)
	}

	var p provider.Provider
	if cfg.Credential == nil {
		var err error
		p, err = newProvider(cfg, cfg.APIKey)
		if err != nil {
			return nil, fmt.Errorf("create model provider: %w", err)
		}
	}
	return &engine{provider: p, config: cfg, model: model, credential: cfg.Credential}, nil
}

func newProvider(cfg Config, credential string) (provider.Provider, error) {
	var opts []provider.Option
	if cfg.BaseURL != "" {
		opts = append(opts, provider.WithBaseURL(cfg.BaseURL))
	}
	// Keep the runtime adapter aligned with the original server wiring:
	// every provider gets the shared retry policy, including ChatStream.
	opts = append(opts, provider.WithDefaultRetry())
	return provider.New(strings.TrimSpace(cfg.Provider), credential, opts...)
}

type credentialProvider struct {
	config     Config
	credential func(context.Context) (string, error)
}

func (p credentialProvider) provider(ctx context.Context) (provider.Provider, error) {
	credential, err := p.credential(ctx)
	if err != nil {
		return nil, err
	}
	return newProvider(p.config, credential)
}

func (p credentialProvider) Chat(ctx context.Context, req *provider.ChatRequest) (*provider.ChatResponse, error) {
	model, err := p.provider(ctx)
	if err != nil {
		return nil, err
	}
	return model.Chat(ctx, req)
}

func (p credentialProvider) ChatStream(ctx context.Context, req *provider.ChatRequest, onDelta func(provider.StreamDelta)) (*provider.ChatResponse, error) {
	model, err := p.provider(ctx)
	if err != nil {
		return nil, err
	}
	return model.ChatStream(ctx, req, onDelta)
}

// ModelProvider names the provider that serves a model ID: codex-* is the
// Codex sign-in, claude* is Anthropic, everything else is the OpenAI API.
// TODO(integrator): delegate to provider.ProviderForModel once WS-P lands it.
func ModelProvider(model string) string { return provider.ProviderForModel(model) }

// routedProvider builds the provider for each request's model, so one engine
// serves every configured provider and compaction follows the same route.
type routedProvider struct {
	config Config
	retry  bool
}

func (p routedProvider) provider(ctx context.Context, model string) (provider.Provider, error) {
	name := ModelProvider(model)
	credential, err := p.config.Resolve(ctx, name)
	if err != nil {
		return nil, err
	}
	var opts []provider.Option
	if p.config.Endpoint != nil {
		if base := strings.TrimSpace(p.config.Endpoint(name)); base != "" {
			opts = append(opts, provider.WithBaseURL(base))
		}
	}
	if p.config.Client != nil {
		if c := p.config.Client(name); c != nil {
			opts = append(opts, provider.WithHTTPClient(c))
		}
	}
	if p.retry {
		if p.config.Retries != nil {
			n := p.config.Retries()
			if n <= 0 {
				n = -1 // RetryConfig: negative disables retries
			}
			opts = append(opts, provider.WithRetry(provider.RetryConfig{MaxRetries: n}))
		} else {
			opts = append(opts, provider.WithDefaultRetry())
		}
	}
	return provider.New(name, credential, opts...)
}

func (p routedProvider) Chat(ctx context.Context, req *provider.ChatRequest) (*provider.ChatResponse, error) {
	model, err := p.provider(ctx, req.Model)
	if err != nil {
		return nil, err
	}
	return model.Chat(ctx, req)
}

func (p routedProvider) ChatStream(ctx context.Context, req *provider.ChatRequest, onDelta func(provider.StreamDelta)) (*provider.ChatResponse, error) {
	model, err := p.provider(ctx, req.Model)
	if err != nil {
		return nil, err
	}
	return model.ChatStream(ctx, req, onDelta)
}

func isExplicitLocalProvider(name, baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	local := host == "localhost" || host == "127.0.0.1" || host == "::1"
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "ollama", "lmstudio", "lm-studio", "local":
		return strings.TrimSpace(baseURL) != "" && local
	}
	return local
}

func (e *engine) Run(ctx context.Context, req Request) (Result, error) {
	result, err := e.run(ctx, req)
	if req.Hooks != nil && req.Hooks.OnFinish != nil && !result.Suspended {
		req.Hooks.finish(ctx, result, err)
	}
	return result, err
}

func (e *engine) run(ctx context.Context, req Request) (Result, error) {
	if ctx == nil {
		return Result{}, errors.New("run context is required")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = e.model
	}
	if model == "" {
		return Result{}, errors.New("model is not configured")
	}
	continuation, err := decodeContinuation(req.Continuation, req, model)
	if err != nil {
		return Result{}, err
	}
	if req.ApprovalExpiryRecovery {
		return e.finishApprovalExpiry(ctx, req, model, continuation)
	}

	messages := make([]provider.Message, len(req.Messages))
	for i, msg := range req.Messages {
		messages[i] = provider.Message{Role: msg.Role, Content: msg.Content, ImageURLs: append([]string(nil), msg.ImageURLs...)}
	}
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	turnEnded := false
	runCtx, userWait := withUserWaitBudget(runCtx)
	runCtx = withSuspensionControl(runCtx, req.OnSuspend != nil)
	extraTools := make([]agent.ExtraBuiltinTool, 0, len(req.Tools))
	tracker := newToolEventTracker(func(ev ToolEvent) error {
		if req.OnToolEvent != nil {
			if err := req.OnToolEvent(ev); err != nil {
				cancelRun()
				return err
			}
		}
		if req.Hooks != nil && req.Hooks.AfterTool != nil && (ev.Status == "completed" || ev.Status == "failed") {
			req.Hooks.afterTool(runCtx, ev)
		}
		return nil
	})
	resolveIdentity := func(name, args string) tooloutcome.Identity {
		for _, t := range req.Tools {
			if t.Name == name && t.Identity != nil {
				return t.Identity(json.RawMessage(args))
			}
		}
		return tooloutcome.DefaultIdentity(name, json.RawMessage(args))
	}
	tracker.risk = func(name, args string) string { return resolveIdentity(name, args).Risk }
	if req.OnRetry != nil {
		runCtx = provider.WithRetryObserver(runCtx, func(attempt int, _ error, wait time.Duration) { req.OnRetry(attempt, wait) })
	}
	if continuation != nil {
		if err := tracker.restoreContinuation(continuation); err != nil {
			return Result{}, fmt.Errorf("restore tool events: %w", err)
		}
	}
	for _, tool := range req.Tools {
		if strings.TrimSpace(tool.Name) == "" {
			return Result{}, errors.New("runtime tool name is required")
		}
		if tool.Execute == nil {
			return Result{}, fmt.Errorf("runtime tool %q has no executor", tool.Name)
		}
		params := tool.Parameters
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		rawTool := tool
		extraTools = append(extraTools, agent.ExtraBuiltinTool{
			Deferred: tool.Deferred,
			Schema: provider.Tool{
				Name:        rawTool.Name,
				Description: rawTool.Description,
				Parameters:  params,
				Strict:      rawTool.Strict,
			},
			HandlerCtx: func(toolCtx context.Context, args map[string]interface{}) (string, error) {
				if err := tracker.Err(); err != nil {
					return "", err
				}
				callID, err := tracker.start(rawTool.Name)
				if err != nil {
					return "", err
				}
				encoded, err := json.Marshal(args)
				if err != nil {
					return "", fmt.Errorf("encode arguments for %s: %w", rawTool.Name, err)
				}
				if err := tooloutcome.ValidateArguments(params, args); err != nil {
					return "", err
				}
				identity := tooloutcome.DefaultIdentity(rawTool.Name, encoded)
				if rawTool.Identity != nil {
					identity = rawTool.Identity(encoded)
				}
				if rawTool.ResolveIdentity != nil {
					identity, err = rawTool.ResolveIdentity(toolCtx, encoded)
					if err != nil {
						if _, typed := tooloutcome.FromError(err); typed {
							return "", err
						}
						return "", tooloutcome.New(tooloutcome.Permanent, "identity_resolution_failed", "not_executed", "The backend target could not be verified before dispatch. Inspect the target or backend status before proposing this operation again.", "verify_target").Err()
					}
				}
				if err := tooloutcome.CheckBoundary(toolCtx, identity); err != nil {
					return "", err
				}
				if req.Hooks != nil && req.Hooks.BeforeTool != nil {
					ev := ToolEvent{CallID: callID, Name: rawTool.Name, Arguments: string(encoded), Status: "running", Risk: identity.Risk}
					if err := req.Hooks.beforeTool(toolCtx, ev); err != nil {
						return "", err
					}
				}
				// The call runs in a context of its own, so "Stop current step" can end
				// this call without ending the run.
				stepCtx, cancelStep := context.WithCancelCause(toolCtx)
				defer cancelStep(nil)
				if req.BeginStep != nil {
					end := req.BeginStep(func() { cancelStep(ErrStepInterrupted) })
					defer end()
				}
				executionCtx := tooloutcome.WithExecutionIdentity(stepCtx, identity)
				executionCtx = context.WithValue(executionCtx, toolCallIDContextKey{}, callID)
				// A timed-out executor can outlive this call. Its late EndTurn
				// must never terminate another step. An intentional refusal can
				// end a turn too (e.g. an answer after a handoff).
				var endRequested atomic.Bool
				executionCtx = context.WithValue(executionCtx, endTurnContextKey{}, func() { endRequested.Store(true) })
				result, executeErr := executeWithDeadline(executionCtx, rawTool.Name, EffectiveToolTimeout(rawTool), identity.Risk == tooloutcome.Observation, func(ctx context.Context) (string, error) {
					return rawTool.Execute(ctx, encoded)
				})
				turnEnded = endRequested.Load()
				if executeErr != nil && toolCtx.Err() == nil && errors.Is(context.Cause(stepCtx), ErrStepInterrupted) {
					return "", StepInterruptedOutcome(rawTool.Name, identity.Risk == tooloutcome.Observation).Err()
				}
				var suspension *userInputSuspensionError
				if executeErr != nil && !errors.As(executeErr, &suspension) && toolCtx.Err() == nil {
					if _, classified := tooloutcome.FromError(executeErr); !classified {
						status, code, next := tooloutcome.Uncertain, "unclassified_tool_failure", "verify_effect"
						if errors.Is(executeErr, errors.ErrUnsupported) {
							status, code, next = tooloutcome.Permanent, "unsupported_operation", "explain_blocker"
						}
						certainty, explanation := "unknown", executeErr.Error()+" Verify the target state before repeating this call."
						if rawTool.Local && identity.Risk != tooloutcome.Observation && !errors.Is(executeErr, errors.ErrUnsupported) {
							// Local tools refuse before committing; nothing was written.
							status, code, next, certainty = tooloutcome.Permanent, "tool_rejected", "repair_arguments", "not_executed"
							explanation = executeErr.Error() + " Nothing was changed. Fix the cause and call again if still needed."
						}
						if identity.Risk == tooloutcome.Observation {
							status, code, next, certainty = tooloutcome.Permanent, "observation_failed", "explain_blocker", "no_side_effects"
							explanation = executeErr.Error() + " This observation failed without side effects. Fix its precondition (for example, start what it reads) before retrying it, inspect another target, or explain the blocker."
						}
						executeErr = tooloutcome.New(status, code, certainty, explanation, next).Err()
					}
				}
				// A later path lookup cannot establish what this dispatch mutated.
				// Keep its original boundary evidence; unknown creates stay opaque.
				return result, executeErr
			},
		})
	}

	execCtx := models.NewExecutionContext(req.RunID, req.BotID, "")
	defer execCtx.Cancel()
	modelProvider := e.provider
	if e.config.Resolve != nil {
		modelProvider = routedProvider{config: e.config, retry: true}
	} else if e.credential != nil {
		modelProvider = credentialProvider{config: e.config, credential: e.credential}
	}
	var onStream func(string, string)
	if req.OnDelta != nil {
		onStream = func(_ string, delta string) { req.OnDelta(delta) }
	}
	var onToolCallDelta func(provider.ToolCallDelta)
	if req.OnToolCallDelta != nil {
		onToolCallDelta = func(d provider.ToolCallDelta) {
			req.OnToolCallDelta(ToolCallDelta{Index: d.Index, ID: d.ID, Name: d.Name, Arguments: d.Arguments})
		}
	}
	var onThinking func(string, string)
	if req.OnThinking != nil {
		onThinking = func(_ string, delta string) { req.OnThinking(delta) }
	}
	var onReviewDraft func(int, string)
	if req.OnReviewDraft != nil {
		onReviewDraft = func(turnIndex int, content string) {
			if err := req.OnReviewDraft(turnIndex, content); err != nil {
				tracker.setErr(err)
				cancelRun()
			}
		}
	}
	duration := e.config.MaxDuration
	if duration <= 0 {
		duration = defaultMaxDuration
	}
	// A tool-free request (summaries, triage) cannot owe progress reports.
	reports := defaultToolCallsBetweenReports
	if len(req.Tools) == 0 {
		reports = 0
	}
	result, err := agent.RunAgentLoop(agent.AgentConfig{
		Ctx:                        runCtx,
		Provider:                   modelProvider,
		Model:                      model,
		ReasoningEffort:            req.ReasoningEffort,
		System:                     req.System,
		Messages:                   messages,
		ExtraTools:                 extraTools,
		SessionID:                  req.RunID,
		ToolsOnly:                  true,
		Continuation:               continuation,
		ResumeResult:               req.ResumeResult,
		ResumeOutcome:              req.ResumeOutcome,
		ResumeToolResults:          req.ResumeToolResults,
		Attempt:                    req.Attempt,
		OnCheckpoint:               checkpointHook(req, model),
		ResolveToolIdentity:        resolveIdentity,
		ResolveUnknownTool:         resolveDirectTool(req.Tools),
		PromptCacheKey:             promptCacheKey(req),
		OnThinkingChunk:            onThinking,
		OnStreamReset:              req.OnStreamReset,
		OnFinalDraftDemoted:        onReviewDraft,
		MaxToolCallsBetweenReports: reports,
		MaxRunDuration:             duration,
		UserWaitDuration:           userWait.duration,
		OnContextEstimate:          req.OnContextEstimate,
		OnContextBreakdown:         contextBreakdownHook(req.OnContextBreakdown),
		OnReasoningReplayRejected:  req.OnReasoningReplayRejected,
		OnUsage:                    req.OnUsage,
		WebSearchMaxUses:           req.WebSearchMaxUses,
		OnWebSearches: func(searches []provider.WebSearch, billed int64) {
			for _, ws := range searches {
				queued, finished := webSearchToolEvent(ws)
				if tracker.emit(queued) == nil {
					_ = tracker.emit(finished)
				}
			}
			if req.OnWebSearchBilled != nil && billed > 0 {
				req.OnWebSearchBilled(billed)
			}
		},
		WebFetchMaxUses:  req.WebFetchMaxUses,
		WebFetchRunLimit: req.WebFetchRunLimit,
		OnWebFetches: func(fetches []provider.WebFetch, counted int64) {
			for _, wf := range fetches {
				queued, finished := webFetchToolEvent(wf)
				if tracker.emit(queued) == nil {
					_ = tracker.emit(finished)
				}
			}
			if req.OnWebFetchCounted != nil && counted > 0 {
				req.OnWebFetchCounted(counted)
			}
		},
		OnCompact:                req.OnCompact,
		OnStreamChunk:            onStream,
		StructuredOutput:         req.StructuredOutput,
		ForceToolUse:             req.ForceToolUse,
		PlanReminder:             req.PlanReminder,
		PlanReminderAfter:        req.PlanReminderAfter,
		OnToolCallDelta:          onToolCallDelta,
		EndOnEmptyFinal:          req.EndOnEmptyFinal,
		BeforeFinalResponse:      req.BeforeFinalResponse,
		DrainInbox:               req.DrainInbox,
		Steer:                    req.Steer,
		SteerPending:             req.SteerPending,
		TurnEnded:                func() bool { return turnEnded },
		FinalResponseRepairTools: append([]string(nil), req.FinalResponseRepairTools...),
		BeforeModelCall: func() error {
			if req.BeforeModelCall == nil {
				return nil
			}
			if err := req.BeforeModelCall(); err != nil {
				cancelRun()
				return err
			}
			return nil
		},
		OnAssistantTurn: func(turnIndex int, content string) {
			if req.OnAssistantTurn == nil {
				return
			}
			if err := req.OnAssistantTurn(turnIndex, content); err != nil {
				tracker.setErr(err)
				cancelRun()
			}
		},
		OnMessage: func(msg provider.Message) {
			if len(msg.ToolCalls) > 0 {
				tracker.queue(msg.ToolCalls)
				if tracker.Err() != nil {
					cancelRun()
				}
				return
			}
			if msg.Role == "tool" {
				tracker.finish(msg)
				if tracker.Err() != nil {
					cancelRun()
				}
			}
		},
	}, execCtx)
	if callbackErr := tracker.Err(); callbackErr != nil {
		return Result{}, callbackErr
	}
	if err != nil {
		return Result{}, err
	}
	if result.Suspended {
		if result.Continuation == nil || strings.TrimSpace(result.QuestionID) == "" || result.QuestionID != result.Continuation.QuestionID {
			return Result{}, errors.New("agent returned invalid suspension state")
		}
		if req.OnSuspend == nil {
			return Result{}, errors.New("agent suspended without a durable suspension callback")
		}
		// Recheck the caller-owned safe boundary immediately before persisting a
		// waiting run. This prevents a just-arrived cancellation or steering
		// decision from being buried beneath a checkpoint.
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if req.BeforeModelCall != nil {
			if err := req.BeforeModelCall(); err != nil {
				if ctx.Err() != nil {
					return Result{}, ctx.Err()
				}
				return Result{}, fmt.Errorf("before suspend: %w", err)
			}
		}
		checkpoint, err := encodeContinuation(req, model, result.Continuation)
		if err != nil {
			return Result{}, err
		}
		if err := req.OnSuspend(result.QuestionID, checkpoint); err != nil {
			return Result{}, err
		}
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		return Result{
			InputTokens:  result.TotalUsage.InputTokens,
			OutputTokens: result.TotalUsage.OutputTokens,
			Suspended:    true,
		}, nil
	}
	if result.Cancelled {
		// A cancelled loop carries no final answer. Reporting it as a successful
		// empty result let callers finish an interrupted run as done.
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if err := runCtx.Err(); err != nil {
			return Result{}, err
		}
		return Result{}, context.Canceled
	}
	if turnEnded && ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	return Result{
		TurnEnded:       turnEnded,
		Content:         result.Content,
		BudgetExhausted: result.BudgetExhausted, BudgetReason: result.BudgetReason,
		InputTokens:  result.TotalUsage.InputTokens,
		OutputTokens: result.TotalUsage.OutputTokens,
	}, nil
}

// promptCacheKey shares the provider cache across a conversation's runs.
func promptCacheKey(req Request) string {
	if key := strings.TrimSpace(req.ConversationID); key != "" {
		return key
	}
	return req.RunID
}

func contextBreakdownHook(fn func(ContextBreakdown)) func(agent.ContextBreakdown) {
	if fn == nil {
		return nil
	}
	return func(b agent.ContextBreakdown) {
		fn(ContextBreakdown{System: b.System, Messages: b.Messages, Reasoning: b.Reasoning})
	}
}

// resolveDirectTool reroutes a call made under a concrete tool name to the
// generic dispatcher that owns it, as {"name": <canonical>, "arguments": <args>}.
// Only a JSON-object argument payload is rerouted; the dispatcher then applies
// its own resolution and gate unchanged.
func resolveDirectTool(tools []Tool) func(context.Context, string, string) (string, string, bool) {
	var dispatchers []Tool
	for _, t := range tools {
		if t.ResolveDirectName != nil {
			dispatchers = append(dispatchers, t)
		}
	}
	if len(dispatchers) == 0 {
		return nil
	}
	return func(ctx context.Context, name, arguments string) (string, string, bool) {
		var obj map[string]json.RawMessage
		if json.Unmarshal([]byte(arguments), &obj) != nil || obj == nil {
			return "", "", false
		}
		for _, d := range dispatchers {
			canonical, ok := d.ResolveDirectName(ctx, name)
			if !ok {
				continue
			}
			wrapped, err := json.Marshal(map[string]json.RawMessage{"name": mustJSON(canonical), "arguments": json.RawMessage(arguments)})
			if err != nil {
				return "", "", false
			}
			return d.Name, string(wrapped), true
		}
		return "", "", false
	}
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// BoundaryCheckpoint validates a stored boundary checkpoint against its run
// and Bot without needing the model, for startup recovery and claim-time
// settlement. A checkpoint this build cannot read is an error, never a guess.
func BoundaryCheckpoint(raw json.RawMessage, runID, botID string) (*agent.Continuation, error) {
	var checkpoint continuationEnvelope
	if err := json.Unmarshal(raw, &checkpoint); err != nil {
		return nil, fmt.Errorf("decode runtime continuation: %w", err)
	}
	if checkpoint.Version != continuationVersion {
		return nil, fmt.Errorf("unsupported runtime continuation version %d", checkpoint.Version)
	}
	if checkpoint.RunID != runID || checkpoint.BotID != botID {
		return nil, errors.New("runtime checkpoint identity does not match run")
	}
	if err := agent.ValidateContinuation(checkpoint.Agent); err != nil {
		return nil, fmt.Errorf("invalid runtime continuation: %w", err)
	}
	if checkpoint.Agent.EffectiveKind() != agent.ContinuationBoundary {
		return nil, errors.New("runtime checkpoint is not a boundary snapshot")
	}
	return checkpoint.Agent, nil
}
