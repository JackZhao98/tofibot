package app

import (
	"bytes"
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
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var c MCPConsequence
	if dec.Decode(&c) != nil || c.Reversible == nil || c.Outward == nil {
		return nil, false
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
	return &c, true
}

// mcpConsequenceTier derives the card tier from the reviewer's own labels. It
// fails closed: a missing or incomplete reading, a host-made verdict, high
// risk, an irreversible, outward-facing or money-moving call is a full card.
// The cautious level never uses the light form.
func mcpConsequenceTier(result mcpReviewResult, level string) string {
	c := result.Consequence
	if level == autoAllowCautious || c == nil || c.Reversible == nil || c.Outward == nil || result.Source != "" || result.RiskLevel == "high" {
		return mcpTierApproval
	}
	if !*c.Reversible || *c.Outward || c.Amount != "" {
		return mcpTierApproval
	}
	return mcpTierConfirm
}
