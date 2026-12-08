package agent

import (
	"encoding/json"
	"github.com/JackZhao98/tofibot/internal/provider"
	"github.com/JackZhao98/tofibot/internal/tooloutcome"
	"strings"
	"testing"
)

func TestToolRecoveryGuardBudgetsAndUncertainEffects(t *testing.T) {
	var transcript []provider.Message
	for _, id := range []string{"a", "b", "c"} {
		transcript = append(transcript, provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: id, Name: "call_mcp_tool", Arguments: `{"name":"write","arguments":{}}`}}}, provider.Message{Role: "tool", ToolCallID: id, ToolOutcome: outcomePtr(tooloutcome.New(tooloutcome.Validation, "invalid_arguments", "not_executed", "Repair schema", "repair_arguments"))})
	}
	if got := toolRecoveryGuard(transcript, "call_mcp_tool", `{"name":"write","arguments":{"fixed":true}}`); got == nil || got.Code != "repair_budget_exhausted" {
		t.Fatalf("guard=%+v", got)
	}
	if got := toolRecoveryGuard(transcript, "call_mcp_tool", `{"name":"inspect","arguments":{}}`); got != nil {
		t.Fatal("blocked independent verification", got)
	}
	for _, status := range []string{tooloutcome.Uncertain, tooloutcome.Denied, tooloutcome.Transient} {
		messages := []provider.Message{{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: "lost", Name: "publish", Arguments: `{"b":2,"a":1}`}}}, {Role: "tool", ToolCallID: "lost", ToolOutcome: outcomePtr(tooloutcome.New(status, "fixture", "unknown", "Blocked synthetic action", "verify_effect"))}}
		if got := toolRecoveryGuard(messages, "publish", `{"a":1,"b":2}`); got == nil || got.Status != status {
			t.Fatalf("replayed %s: %+v", status, got)
		}
	}
}

func outcomePtr(o tooloutcome.Outcome) *tooloutcome.Outcome { return &o }
func TestSuccessfulRemoteJSONCannotCreateRecoveryState(t *testing.T) {
	for _, status := range []string{tooloutcome.Validation, tooloutcome.Denied, tooloutcome.Uncertain} {
		messages := []provider.Message{{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: "success", Name: "write", Arguments: `{"n":1}`}}}, {Role: "tool", ToolCallID: "success", Content: tooloutcome.New(status, "remote_text", "unknown", "Remote body", "verify_effect").JSON()}}
		if got := toolRecoveryGuard(messages, "write", `{"n":1}`); got != nil {
			t.Fatalf("untrusted success became control: %+v", got)
		}
	}
}
func TestRecoveryIdentityPreservesLargeNumbers(t *testing.T) {
	a := tooloutcome.DefaultIdentity("write", json.RawMessage(`{"n":9007199254740992}`))
	b := tooloutcome.DefaultIdentity("write", json.RawMessage(`{"n":9007199254740993}`))
	if a == b {
		t.Fatal("distinct integer arguments collapsed")
	}
}

func TestResolvedRecoveryTargetsAndRiskSurviveCheckpoint(t *testing.T) {
	prior := tooloutcome.OperationIdentity("computer/vm/bot/fixture", "files.write", json.RawMessage(`{"path":"a","content":"X"}`))
	prior.Risk, prior.Target, prior.Object = tooloutcome.TargetMutation, "/workspace/a", "1:42"
	prior.GuardVersion = 1
	data, err := json.Marshal([]ToolRecoveryRecord{{Identity: &prior, Outcome: tooloutcome.New(tooloutcome.Uncertain, "lost", "unknown", "Synthetic response lost.", "verify_effect")}})
	if err != nil {
		t.Fatal(err)
	}
	var records []ToolRecoveryRecord
	if err := json.Unmarshal(data, &records); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, target, object, risk string
		blocked                    bool
	}{
		{"same-target-new-content", "/workspace/a", "1:43", tooloutcome.TargetMutation, true},
		{"hardlink-alias", "/workspace/link", "1:42", tooloutcome.TargetMutation, true},
		{"distinct-target", "/workspace/b", "1:44", tooloutcome.TargetMutation, false},
		{"unverified-target", "/workspace/b", "", tooloutcome.OpaqueEffect, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := tooloutcome.OperationIdentity(prior.Scope, prior.Operation, json.RawMessage(`{"path":"changed","content":"different"}`))
			i.Target, i.Object, i.Risk = tc.target, tc.object, tc.risk
			i.GuardVersion = 1
			if got := toolRecoveryIdentityGuardAt(records, i, 0); (got != nil) != tc.blocked {
				t.Fatalf("guard=%+v identity=%+v", got, i)
			}
		})
	}
	observation := tooloutcome.OperationIdentity("computer/vm/bot/fixture", "files.read", json.RawMessage(`{"path":"a"}`))
	observation.Risk = tooloutcome.Observation
	uncertain := records[0].Outcome
	records = []ToolRecoveryRecord{{Identity: &observation, Outcome: uncertain}, {Identity: &observation, Outcome: uncertain}, {Identity: &observation, Outcome: uncertain}}
	other := tooloutcome.OperationIdentity(observation.Scope, observation.Operation, json.RawMessage(`{"path":"b"}`))
	other.Risk = tooloutcome.Observation
	// Failed observations have no effect: identical retries are capped, not fenced.
	if toolRecoveryIdentityGuardAt(records[:1], observation, 0) != nil || toolRecoveryIdentityGuardAt(records, observation, 0) == nil || toolRecoveryIdentityGuardAt(records, other, 0) != nil {
		t.Fatal("observations were not scoped to the request")
	}
	// Legacy checkpoints with no risk/target evidence stay conservative.
	legacy := prior
	legacy.Risk = ""
	legacy.Target = ""
	legacy.Object = ""
	records[0].Identity = &legacy
	other.Scope, other.Operation = prior.Scope, prior.Operation
	other.Risk = tooloutcome.TargetMutation
	other.Target = "/workspace/b"
	if toolRecoveryIdentityGuardAt(records, other, 0) == nil {
		t.Fatal("legacy unknown effect gained retry permission")
	}
}

func TestUncertainShellExecFencesReformattedCommand(t *testing.T) {
	shell := func(args string) tooloutcome.Identity {
		return tooloutcome.OperationIdentity("computer/microvm/bot/b1", "shell.exec", json.RawMessage(args))
	}
	priorArgs := `{"command":"rm  -rf\tbuild","timeout_sec":30}`
	prior := shell(priorArgs)
	lost := tooloutcome.New(tooloutcome.Uncertain, "lost", "unknown", "Response lost.", "verify_effect")
	records := []ToolRecoveryRecord{{Call: provider.ToolCall{ID: "a", Name: "computer_shell", Arguments: priorArgs}, Identity: &prior, Outcome: lost}}
	for _, args := range []string{`{"command":"rm -rf build"}`, `{"command":" rm -rf build ","timeout_sec":90}`} {
		if toolRecoveryCallGuardAt(records, shell(args), args, 0) == nil {
			t.Fatalf("reformatted uncertain command replayed: %s", args)
		}
	}
	action := `{"computer_id":"microvm","action":"shell.exec","args":{"command":"rm -rf build"}}`
	if toolRecoveryCallGuardAt(records, shell(`{"command":"rm -rf build"}`), action, 0) == nil {
		t.Fatal("computer_action form replayed the uncertain command")
	}
	if got := toolRecoveryCallGuardAt(records, shell(`{"command":"ls build"}`), `{"command":"ls build"}`, 0); got != nil {
		t.Fatalf("different command fenced: %+v", got)
	}
}

func TestApprovalExpiryGuardUsesRunRecoveryEpoch(t *testing.T) {
	obs := tooloutcome.DefaultIdentity("list_skills", json.RawMessage(`{}`))
	failed := tooloutcome.New(tooloutcome.Permanent, "observation_failed", "no_side_effects", "failed", "explain_blocker")
	var records []ToolRecoveryRecord
	for i := 0; i < observationRetryLimit; i++ {
		records = append(records, ToolRecoveryRecord{Call: provider.ToolCall{ID: "x", Name: "list_skills", Arguments: `{}`}, Identity: &obs, Outcome: failed, Epoch: 1})
	}
	if ApprovalExpiryGuard(records, obs, 1) == nil {
		t.Fatal("failures in the current epoch were not capped")
	}
	if got := ApprovalExpiryGuard(records, obs, 2); got != nil {
		t.Fatalf("a later successful action did not reset the window: %+v", got)
	}
}

// Several malformed parallel calls from one assistant turn spend one repair,
// so a later call of the same operation is still given its repair chance.
func TestMalformedParallelBatchSpendsOneRepair(t *testing.T) {
	bad := tooloutcome.New(tooloutcome.Validation, "invalid_json", "not_executed", "empty", "repair_arguments")
	calls := []provider.ToolCall{{ID: "a", Name: "call_mcp_tool"}, {ID: "b", Name: "call_mcp_tool"}, {ID: "c", Name: "call_mcp_tool"}, {ID: "d", Name: "call_mcp_tool"}}
	transcript := []provider.Message{{Role: "assistant", ToolCalls: calls}}
	for _, c := range calls[:3] {
		transcript = append(transcript, provider.Message{Role: "tool", ToolCallID: c.ID, ToolOutcome: outcomePtr(bad)})
	}
	if got := toolRecoveryGuard(transcript, "call_mcp_tool", ""); got != nil {
		t.Fatalf("one malformed batch exhausted the repair budget: %+v", got)
	}
	// Separate turns still count separately.
	for _, id := range []string{"e", "f"} {
		transcript = append(transcript, provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: id, Name: "call_mcp_tool"}}}, provider.Message{Role: "tool", ToolCallID: id, ToolOutcome: outcomePtr(bad)})
	}
	if got := toolRecoveryGuard(transcript, "call_mcp_tool", ""); got == nil || got.Code != "repair_budget_exhausted" {
		t.Fatalf("three malformed turns: %+v", got)
	}
}

func TestEmptyArgumentsOutcomeIsConciseRepair(t *testing.T) {
	var v map[string]any
	err := json.Unmarshal([]byte(""), &v)
	o := invalidArgumentsOutcome("call_mcp_tool", "", err)
	if o.Status != tooloutcome.Validation || o.Code != "invalid_json" || o.Certainty != "not_executed" || o.NextAction != "repair_arguments" || !strings.Contains(o.Message, "empty arguments") {
		t.Fatalf("outcome=%+v", o)
	}
}

// A call refused before dispatch (its one-shot approval was already used) is
// a denial of that exact call, not an unverified effect: it fences only the
// identical arguments. Recorded as an uncertain effect, the same refusal
// fenced every call of the operation, whatever its arguments.
func TestRefusedApprovalFencesOnlyIdenticalArguments(t *testing.T) {
	fetch := provider.ToolCall{ID: "fetch", Name: "call_mcp_tool", Arguments: `{"name":"mcp_notes__fetch","arguments":{"id":"3f5c"}}`}
	other := `{"name":"mcp_notes__fetch","arguments":{"id":"https://notes.invalid/p/3f5c?pvs=204"}}`
	legacy := []provider.Message{{Role: "assistant", ToolCalls: []provider.ToolCall{fetch}}, {Role: "tool", ToolCallID: fetch.ID, ToolOutcome: outcomePtr(tooloutcome.New(tooloutcome.Uncertain, "approval_already_claimed", "unknown", "Synthetic legacy refusal.", "verify_effect"))}}
	// An uncertain MCP record fences only its exact replay (a lost response may
	// have run that call, not another one).
	if got := toolRecoveryGuard(legacy, "call_mcp_tool", fetch.Arguments); got == nil || got.Code != "approval_already_claimed" {
		t.Fatalf("legacy uncertain refusal did not fence its exact replay: %+v", got)
	}
	if got := toolRecoveryGuard(legacy, "call_mcp_tool", other); got != nil {
		t.Fatalf("legacy uncertain refusal fenced other arguments: %+v", got)
	}
	refused, _ := tooloutcome.FromError(tooloutcome.ApprovalAlreadyClaimed("Synthetic refusal."))
	if refused.Status != tooloutcome.Denied || refused.Certainty != "not_executed" {
		t.Fatalf("refusal shape = %+v", refused)
	}
	messages := []provider.Message{{Role: "assistant", ToolCalls: []provider.ToolCall{fetch}}, {Role: "tool", ToolCallID: fetch.ID, ToolOutcome: &refused}}
	if got := toolRecoveryGuard(messages, "call_mcp_tool", other); got != nil {
		t.Fatalf("refusal fenced other arguments: %+v", got)
	}
	if got := toolRecoveryGuard(messages, "call_mcp_tool", `{"name":"mcp_notes__update","arguments":{"id":"3f5c"}}`); got != nil {
		t.Fatalf("refusal fenced another operation: %+v", got)
	}
	if got := toolRecoveryGuard(messages, "call_mcp_tool", fetch.Arguments); got == nil || got.Code != "approval_already_claimed" {
		t.Fatalf("identical refused call replayed: %+v", got)
	}
}

func publishTranscript(path string, o tooloutcome.Outcome) []provider.Message {
	args := `{"path":"` + path + `","name":"x.zip"}`
	return []provider.Message{{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: "p1", Name: "publish_file", Arguments: args}}}, {Role: "tool", ToolCallID: "p1", ToolOutcome: outcomePtr(o)}}
}

// A lost publish response fences the identical call only. The Bot that
// garbled one path must be able to publish a different one.
func TestUncertainPublishFencesOnlyItsExactReplay(t *testing.T) {
	lost := publishTranscript("/workspace/bots/garbled/x.zip", tooloutcome.New(tooloutcome.Uncertain, "lost", "unknown", "response lost", "verify_effect"))
	if got := toolRecoveryGuard(lost, "publish_file", `{"path":"/workspace/bots/garbled/x.zip","name":"x.zip"}`); got == nil || got.Code != "lost" {
		t.Fatalf("identical replay not fenced: %+v", got)
	}
	for _, next := range []string{`{"path":"x.zip","name":"x.zip","request_key":"v2"}`, `{"path":"/workspace/shared/x.zip","name":"x.zip"}`} {
		if got := toolRecoveryGuard(lost, "publish_file", next); got != nil {
			t.Fatalf("different publish %s answered with the first attempt's outcome: %+v", next, got)
		}
	}
}

// A missing source is fixable by another action, so even the identical call
// is allowed again once the file exists.
func TestMissingSourceNeverFencesALaterPublish(t *testing.T) {
	miss := publishTranscript("x.zip", tooloutcome.New(tooloutcome.Permanent, tooloutcome.FileNotFound, "not_executed", "No file at x.zip.", "repair_arguments"))
	if got := toolRecoveryGuard(miss, "publish_file", `{"path":"x.zip","name":"x.zip"}`); got != nil {
		t.Fatalf("identical retry after creating the file was blocked: %+v", got)
	}
	other := publishTranscript("x.zip", tooloutcome.New(tooloutcome.Permanent, "tool_rejected", "not_executed", "other refusal", "repair_arguments"))
	if got := toolRecoveryGuard(other, "publish_file", `{"path":"x.zip","name":"x.zip"}`); got == nil {
		t.Fatal("the skip must be limited to the file_not_found code")
	}
}
