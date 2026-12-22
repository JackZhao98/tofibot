package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/JackZhao98/tofibot/internal/provider"
)

func tptr(b bool) *bool { return &b }

func TestMCPConsequenceTierFailsClosed(t *testing.T) {
	light := &MCPConsequence{Summary: "x", Reversible: tptr(true), Outward: tptr(false), Scope: "one", Destructive: tptr(false), Access: tptr(false)}
	with := func(f func(*MCPConsequence)) *MCPConsequence { c := *light; f(&c); return &c }
	sixth := []struct {
		name string
		c    *MCPConsequence
	}{
		{"many items", with(func(c *MCPConsequence) { c.Scope = "many" })},
		{"no scope", with(func(c *MCPConsequence) { c.Scope = "" })},
		{"destructive", with(func(c *MCPConsequence) { c.Destructive = tptr(true) })},
		{"destructive unknown", with(func(c *MCPConsequence) { c.Destructive = nil })},
		{"access change", with(func(c *MCPConsequence) { c.Access = tptr(true) })},
		{"access unknown", with(func(c *MCPConsequence) { c.Access = nil })},
	}
	for _, s := range sixth {
		if got := mcpConsequenceTier(mcpReviewResult{Consequence: s.c, RiskLevel: "low"}, autoAllowBalanced); got != mcpTierApproval {
			t.Errorf("%s: tier=%s want approval", s.name, got)
		}
	}
	cases := []struct {
		name  string
		res   mcpReviewResult
		level string
		want  string
	}{
		{"light balanced", mcpReviewResult{Consequence: light, RiskLevel: "low"}, autoAllowBalanced, mcpTierConfirm},
		{"light hands off", mcpReviewResult{Consequence: light, RiskLevel: "medium"}, autoAllowHandsOff, mcpTierConfirm},
		{"cautious never light", mcpReviewResult{Consequence: light, RiskLevel: "low"}, autoAllowCautious, mcpTierApproval},
		{"absent reading", mcpReviewResult{RiskLevel: "low"}, autoAllowBalanced, mcpTierApproval},
		{"missing flags", mcpReviewResult{Consequence: &MCPConsequence{Summary: "x"}, RiskLevel: "low"}, autoAllowBalanced, mcpTierApproval},
		{"irreversible", mcpReviewResult{Consequence: &MCPConsequence{Summary: "x", Reversible: tptr(false), Outward: tptr(false)}, RiskLevel: "low"}, autoAllowHandsOff, mcpTierApproval},
		{"outward", mcpReviewResult{Consequence: &MCPConsequence{Summary: "x", Reversible: tptr(true), Outward: tptr(true)}, RiskLevel: "low"}, autoAllowHandsOff, mcpTierApproval},
		{"money", mcpReviewResult{Consequence: &MCPConsequence{Summary: "x", Amount: "10 USD", Reversible: tptr(true), Outward: tptr(false)}, RiskLevel: "low"}, autoAllowHandsOff, mcpTierApproval},
		{"high risk", mcpReviewResult{Consequence: light, RiskLevel: "high"}, autoAllowHandsOff, mcpTierApproval},
		{"host verdict", mcpReviewResult{Consequence: light, RiskLevel: "low", Source: mcpDecisionSourceTier}, autoAllowHandsOff, mcpTierApproval},
	}
	for _, c := range cases {
		if got := mcpConsequenceTier(c.res, c.level); got != c.want {
			t.Errorf("%s: tier=%s want %s", c.name, got, c.want)
		}
	}
}

func TestParseMCPReviewConsequence(t *testing.T) {
	const digest = "d"
	reply := func(decision string, cons any) *provider.ChatResponse {
		m := map[string]any{"decision": decision, "reason": "r", "context_digest": digest, "risk_level": "low", "confirmation_required": decision == "needs_human"}
		if cons != nil {
			m["consequence"] = cons
		}
		raw, _ := json.Marshal(m)
		return &provider.ChatResponse{Content: string(raw)}
	}
	good := map[string]any{"summary": "s", "recipient": "", "amount": "", "affects": "a", "reversible": true, "outward": false, "scope": "one", "destructive": false, "access": false}
	if out, _, err := parseMCPReview(reply("needs_human", good), digest); err != nil || out.Consequence == nil || !*out.Consequence.Reversible {
		t.Fatalf("good consequence rejected: %v", err)
	}
	if out, _, err := parseMCPReview(reply("needs_human", nil), digest); err != nil || out.Consequence != nil {
		t.Fatalf("absent consequence must parse as nil: %v", err)
	}
	for name, bad := range map[string]any{
		"missing flag":  map[string]any{"summary": "s", "recipient": "", "amount": "", "affects": ""},
		"unknown field": map[string]any{"summary": "s", "recipient": "", "amount": "", "affects": "", "reversible": true, "outward": false, "x": 1},
		"empty summary": map[string]any{"summary": " ", "recipient": "", "amount": "", "affects": "", "reversible": true, "outward": false, "scope": "one", "destructive": false, "access": false},
		"wrong type":    "text",
	} {
		if _, _, err := parseMCPReview(reply("needs_human", bad), digest); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, _, err := parseMCPReview(reply("allow", good), digest); err == nil {
		t.Error("consequence on allow accepted")
	}
	delete(good, "amount")
	if _, _, err := parseMCPReview(reply("allow", good), digest); err == nil {
		t.Error("incomplete consequence on allow accepted")
	}
	if out, _, err := parseMCPReview(reply("needs_human", good), digest); err != nil || mcpConsequenceTier(out, autoAllowBalanced) != mcpTierApproval {
		t.Fatalf("missing amount must keep the approval card: %+v %v", out, err)
	}
}

func TestAutoAllowLevelStoredAndInvalidates(t *testing.T) {
	f := newAutoReviewFixture(t)
	x, err := f.s.store.getAutoReviewSettings()
	if err != nil || x.AutoAllow != autoAllowBalanced {
		t.Fatalf("default=%+v %v", x, err)
	}
	if f.s.store.putAutoAllowLevel("bogus") == nil {
		t.Fatal("invalid level accepted")
	}
	if err := f.s.store.putAutoAllowLevel(autoAllowHandsOff); err != nil {
		t.Fatal(err)
	}
	y, _ := f.s.store.getAutoReviewSettings()
	if y.AutoAllow != autoAllowHandsOff || y.Revision != x.Revision+1 {
		t.Fatalf("after=%+v before=%+v", y, x)
	}
}

func TestHandsOffAutoAllowsOnlyLightNeedsHuman(t *testing.T) {
	for _, tc := range []struct {
		name string
		cons map[string]any
		want string
		runs bool
	}{
		{"light", map[string]any{"summary": "s", "recipient": "", "amount": "", "affects": "a", "reversible": true, "outward": false, "scope": "one", "destructive": false, "access": false}, "approved", true},
		{"outward", map[string]any{"summary": "s", "recipient": "x", "amount": "", "affects": "a", "reversible": true, "outward": true}, "human_required", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAutoReviewFixture(t)
			setSyntheticMCPEffect(t, f)
			if err := f.s.store.putAutoReviewMode("auto"); err != nil {
				t.Fatal(err)
			}
			if err := f.s.store.putAutoAllowLevel(autoAllowHandsOff); err != nil {
				t.Fatal(err)
			}
			f.p.reply = func(_ context.Context, req *provider.ChatRequest) (*provider.ChatResponse, error) {
				var in struct {
					Digest string `json:"context_digest"`
				}
				_ = json.Unmarshal([]byte(req.Messages[0].Content), &in)
				raw, _ := json.Marshal(map[string]any{"decision": "needs_human", "reason": "r", "context_digest": in.Digest, "risk_level": "medium", "confirmation_required": true, "consequence": tc.cons})
				return &provider.ChatResponse{Content: string(raw)}, nil
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() { defer close(done); _ = f.execute(ctx) }()
			defer func() { cancel(); <-done }()
			q := waitReviewQuestion(t, f, tc.want)
			if tc.runs {
				// The approved call executes after the review row settles; wait for the effect.
				deadline := time.Now().Add(testBudget(t))
				for f.effects.Load() == 0 && time.Now().Before(deadline) {
					time.Sleep(5 * time.Millisecond)
				}
			} else {
				// A call that must not run: give a wrongly approved one the same chance to show up.
				time.Sleep(200 * time.Millisecond)
			}
			if (f.effects.Load() == 1) != tc.runs {
				t.Fatalf("effects=%d runs=%v", f.effects.Load(), tc.runs)
			}
			if q.Approval.Review.Tier == "" || q.Approval.Review.Consequence == nil {
				t.Fatalf("tier/consequence missing: %+v", q.Approval.Review)
			}
			if tc.runs && (q.AnsweredBy != autoReviewActor || q.Approval.Review.DecisionSource != mcpDecisionSourceAutoAllow) {
				t.Fatalf("decision source: %+v", q)
			}
		})
	}
}

func TestMCPConsequenceNeverInfersNoCharge(t *testing.T) {
	const base = `{"summary":"Update","recipient":"","affects":"record","reversible":true,"outward":false,"scope":"one","destructive":false,"access":false`
	for _, tail := range []string{`}`, `,"amount":null}`, `,"amount":"5","amount":""}`, `,"amount":"","Outward":false}`, `,"amount":"","outward":false}`} {
		c, ok := parseMCPConsequence(json.RawMessage(base + tail))
		if ok && mcpConsequenceSafe(c) {
			t.Fatalf("ambiguous fields cleared automatic execution: %s", tail)
		}
	}
	c, ok := parseMCPConsequence(json.RawMessage(base + `,"amount":""}`))
	if !ok || !mcpConsequenceSafe(c) {
		t.Fatal("fully assessed low-impact call lost automatic eligibility")
	}
}
