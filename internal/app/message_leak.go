package app

import (
	"regexp"
	"strings"

	"github.com/JackZhao98/tofibot/internal/tooloutcome"
)

// Internal planning text occasionally lands in the visible channel: the model
// writes its draft instructions to itself ("Need output tool only. State
// legal. Maybe links...") as plain final text, or even inside send_message.
// The Message protocol already declares text outside the tool private, but a
// plain-text final was still published as the answer, so the leak reached
// the person verbatim. looksLikeInternalPlan is a conservative detector for
// that shape: telegraphic self-instructions about how to produce the reply,
// not a reply itself. It requires several independent signals so ordinary
// answers (including short English ones) pass untouched.

var (
	// Meta talk about producing the reply: the tool, formatting, tone, length.
	leakMetaOutput = regexp.MustCompile(`(?i)\b(output tool|send_message|headings?|format(ting)?|tone|casual|one short|word count|bullet(s| list)?|markdown)\b`)
	// Plan talk about tool use that has not happened yet.
	leakToolPlan = regexp.MustCompile(`(?i)\b(need (to )?(search|call|use|check)|search by|maybe links?|checked source|use (the )?tool|call (the )?tool|state legal|exact stuff)\b`)
	// Sentence-initial self-imperatives.
	leakImperative = regexp.MustCompile(`(?i)^(need|must|use|state|note|keep|avoid|mention|remember|make sure|do not|don't)\b`)
)

func looksLikeInternalPlan(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > 600 {
		return false
	}
	signals := 0
	if leakMetaOutput.MatchString(text) {
		signals++
	}
	if leakToolPlan.MatchString(text) {
		signals++
	}
	// Split into sentence fragments; internal plans are mostly short
	// imperative fragments rather than addressed prose.
	fragments := strings.FieldsFunc(text, func(r rune) bool { return r == '.' || r == '?' || r == '!' || r == '\n' })
	imperatives, total := 0, 0
	for _, f := range fragments {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		total++
		if leakImperative.MatchString(f) {
			imperatives++
		}
	}
	if imperatives >= 2 {
		signals++
	}
	if total >= 3 && imperatives*2 >= total {
		signals++
	}
	return signals >= 3
}

// messageLeakError refuses leaked planning text privately: the person never sees
// it, and the model is told to do the work and then answer for real.
func messageLeakError() error {
	return tooloutcome.New(tooloutcome.Transient, "say_internal_plan", "not_executed", "That text reads as your internal plan, not a reply to the person, so it was not delivered. Do the work now with your tools (search, open pages, or whatever the request needs), then send the actual reply through send_message in the person's language. Keep planning private.", "retry").Err()
}
