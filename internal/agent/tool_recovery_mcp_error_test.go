package agent

import (
	"encoding/json"
	"testing"

	"github.com/JackZhao98/tofibot/internal/provider"
	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

func mcpCallArgs(t *testing.T, args string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"name": "mcp_synth__update_page", "arguments": json.RawMessage(args)})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func mcpRecord(t *testing.T, id, args string, o tooloutcome.Outcome) ToolRecoveryRecord {
	return ToolRecoveryRecord{Call: provider.ToolCall{ID: id, Name: "call_mcp_tool", Arguments: mcpCallArgs(t, args)}, Outcome: o, Batch: id}
}

func reportedError() tooloutcome.Outcome {
	return tooloutcome.New(tooloutcome.Permanent, "mcp_reported_error", "reported_by_tool", "The MCP tool returned an error.", "repair_arguments")
}

func guardMCP(t *testing.T, records []ToolRecoveryRecord, args string) *tooloutcome.Outcome {
	raw := mcpCallArgs(t, args)
	return toolRecoveryCallGuardAt(records, tooloutcome.DefaultIdentity("call_mcp_tool", json.RawMessage(raw)), raw, 0)
}

// A tool-reported error lets the model fix the call and try other arguments,
// replays an identical call, and stops after toolErrorLimit errors.
func TestMCPReportedErrorAllowsCorrectionWithinLimit(t *testing.T) {
	records := []ToolRecoveryRecord{mcpRecord(t, "c1", `{"content":"a"}`, reportedError())}
	if o := guardMCP(t, records, `{"content":"b"}`); o != nil {
		t.Fatalf("corrected call blocked: %+v", o)
	}
	if o := guardMCP(t, records, `{"content":"a"}`); o == nil || o.Code != "mcp_reported_error" {
		t.Fatalf("identical call not replayed: %+v", o)
	}
	records = append(records, mcpRecord(t, "c2", `{"content":"b"}`, reportedError()))
	if o := guardMCP(t, records, `{"content":"c"}`); o != nil {
		t.Fatalf("second correction blocked: %+v", o)
	}
	records = append(records, mcpRecord(t, "c3", `{"content":"c"}`, reportedError()))
	if o := guardMCP(t, records, `{"content":"d"}`); o == nil || o.Code != "tool_error_limit" || o.Certainty != "not_executed" {
		t.Fatalf("fourth call after three errors: %+v", o)
	}
}

// A lost MCP response fences only its exact replay.
func TestMCPUncertainFencesExactReplayOnly(t *testing.T) {
	lost := tooloutcome.New(tooloutcome.Uncertain, "mcp_result_unknown", "unknown", "lost", "verify_effect")
	records := []ToolRecoveryRecord{mcpRecord(t, "c1", `{"content":"a"}`, lost)}
	if o := guardMCP(t, records, `{"content":"a"}`); o == nil || o.Code != "mcp_result_unknown" {
		t.Fatalf("exact replay not fenced: %+v", o)
	}
	if o := guardMCP(t, records, `{"content":"b"}`); o != nil {
		t.Fatalf("different call fenced: %+v", o)
	}
}

// Parallel calls in one turn that hit the same tool error are one attempt.
func TestMCPReportedErrorsInOneTurnCountOnce(t *testing.T) {
	var records []ToolRecoveryRecord
	for _, id := range []string{"p1", "p2", "p3"} {
		r := mcpRecord(t, id, `{"page":"`+id+`"}`, reportedError())
		r.Batch = "turn-1"
		records = append(records, r)
	}
	if o := guardMCP(t, records, `{"page":"p4"}`); o != nil {
		t.Fatalf("one parallel turn spent the whole budget: %+v", o)
	}
}
