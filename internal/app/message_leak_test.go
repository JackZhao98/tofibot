package app

import "testing"

func TestLooksLikeInternalPlan(t *testing.T) {
	leaks := []string{
		// The reported leak, verbatim shape.
		"Need output tool only. State legal. Maybe links. Note we can search by exact stuff. Must no headings? casual. Use checked source.numerusform, one short.",
		"Need to search first. Use the tool. Keep it casual, no headings. Mention the source.",
	}
	for _, s := range leaks {
		if !looksLikeInternalPlan(s) {
			t.Errorf("leak not detected: %q", s)
		}
	}
	normal := []string{
		"先看《半泽直树》。节奏更快、爽感更直接；看完再接《白色巨塔》。",
		"Watch Hanzawa Naoki first. It is faster and more satisfying, and The Great White Tower lands harder afterwards.",
		"Use the blue button to start. It takes about a minute, and you can stop it any time.",
		"好，我直接给你搜可公开访问的正版观看信息。",
		"I searched and found three legal options. The 4K version is on the official store, and the rental is cheaper than buying.",
	}
	for _, s := range normal {
		if looksLikeInternalPlan(s) {
			t.Errorf("normal reply flagged: %q", s)
		}
	}
}
