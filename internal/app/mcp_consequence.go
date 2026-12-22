package app

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// MCPConsequence is the reviewer's own reading of what a call does, written
// only on needs_human. It is the reviewer's claim, shown as such; the host
// never treats it as a verified fact and never lets it widen what executes.
type MCPConsequence struct {
	Summary    string `json:"summary"`
	Recipient  string `json:"recipient"`
	Amount     string `json:"amount"`
	Affects    string `json:"affects"`
	Reversible *bool  `json:"reversible"`
	Outward    *bool  `json:"outward"`
	// Scope is how much one call touches: "one" item, "many" items, or
	// "all" of a collection or account.
	Scope string `json:"scope,omitempty"`
	// Destructive is true when the call deletes or overwrites existing data.
	Destructive *bool `json:"destructive,omitempty"`
	// Access is true when the call changes accounts, permissions, sharing,
	// security settings or credentials.
	Access *bool `json:"access,omitempty"`
}

// mcpConsequenceSafe is the six-dimension destructiveness check (owner
// 2026-12-08): reversible, not outward, no money, one item, not destructive,
// no access change. Every dimension must be answered and safe.
func mcpConsequenceSafe(c *MCPConsequence) bool {
	return c != nil && c.Reversible != nil && *c.Reversible && c.Outward != nil && !*c.Outward && c.Amount == "" &&
		c.Scope == "one" && c.Destructive != nil && !*c.Destructive && c.Access != nil && !*c.Access
}

const (
	mcpTierConfirm  = "confirm"  // light inline confirm
	mcpTierApproval = "approval" // full approval card

	autoAllowCautious = "cautious"
	autoAllowBalanced = "balanced"
	autoAllowHandsOff = "hands_off"
)

func validAutoAllowLevel(v string) bool {
	return v == autoAllowCautious || v == autoAllowBalanced || v == autoAllowHandsOff
}

func parseMCPConsequence(raw json.RawMessage) (*MCPConsequence, bool) {
	var c MCPConsequence
	var amount *string
	if !decodeReviewFields(raw, map[string]any{
		"summary": &c.Summary, "recipient": &c.Recipient, "amount": &amount, "affects": &c.Affects,
		"reversible": &c.Reversible, "outward": &c.Outward, "scope": &c.Scope, "destructive": &c.Destructive, "access": &c.Access,
	}) || c.Reversible == nil || c.Outward == nil {
		return nil, false
	}
	if amount != nil {
		c.Amount = *amount
	}
	for _, f := range []struct {
		v   *string
		max int
	}{{&c.Summary, 200}, {&c.Recipient, 160}, {&c.Amount, 80}, {&c.Affects, 160}} {
		*f.v = strings.TrimSpace(*f.v)
		if !utf8.ValidString(*f.v) || utf8.RuneCountInString(*f.v) > f.max {
			return nil, false
		}
	}
	if c.Summary == "" {
		return nil, false
	}
	if c.Scope != "" && c.Scope != "one" && c.Scope != "many" && c.Scope != "all" {
		return nil, false
	}
	if amount == nil {
		// Missing is not an explicit statement that no money is involved.
		// Leave the decision to the person, as for an absent consequence.
		return nil, true
	}
	return &c, true
}

// mcpConsequenceTier derives the card tier from the reviewer's own labels. It
// fails closed: a missing or incomplete reading, a host-made verdict, high
// risk, an irreversible, outward-facing or money-moving call is a full card.
// The cautious level never uses the light form.
func mcpConsequenceTier(result mcpReviewResult, level string) string {
	c := result.Consequence
	if level == autoAllowCautious || result.Source != "" || result.RiskLevel == "high" || !mcpConsequenceSafe(c) {
		return mcpTierApproval
	}
	return mcpTierConfirm
}
