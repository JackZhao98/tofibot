package app

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A schedule's title, description and task text often state its clock time ("每天早上 6:00", "every day at 6:00 AM"). A timing edit
// from the form changes only daily_time, so that text went on stating the old time on the card and to the model (a 6:00 task ran at
// 19:14 for 47 days under a card that said 6:00). retimeText rewrites the old wall-clock time in such text to the new one.

// One clock mention: an optional Chinese period word, the time, an optional AM/PM.
var retimeClockRe = regexp.MustCompile(`(\x{51cc}\x{6668}|\x{65e9}\x{4e0a}|\x{65e9}\x{6668}|\x{4e0a}\x{5348}|\x{4e2d}\x{5348}|\x{4e0b}\x{5348}|\x{508d}\x{665a}|\x{665a}\x{4e0a})?(\s*)(\d{1,2})[:\x{ff1a}](\d{2})(\s*)([AaPp]\.?[Mm]\.?)?`)

func retimeClock(hhmm string) (int, int, bool) {
	h, m, ok := strings.Cut(hhmm, ":")
	if !ok {
		return 0, 0, false
	}
	hi, e1 := strconv.Atoi(h)
	mi, e2 := strconv.Atoi(m)
	return hi, mi, e1 == nil && e2 == nil && hi >= 0 && hi < 24 && mi >= 0 && mi < 60
}

func twelveHour(h int) int {
	if h%12 == 0 {
		return 12
	}
	return h % 12
}

// rangeMark is a character that makes a time part of a range ("6:00-7:00", "6:00 到 7:00"): such a time is not the schedule's own.
func rangeMark(r rune) bool {
	switch r {
	case '-', '~', '\u2013', '\u2014', '\uff5e', '\u5230', '\u81f3':
		return true
	}
	return false
}

// retimeText replaces mentions of the old clock time oldHHMM with newHHMM in display text, keeping each mention's form: a 12-hour
// time with AM/PM stays 12-hour with the marker recomputed, a time after a Chinese period word loses the word and turns
// 24-hour, a 24-hour time stays 24-hour. A time inside
// a range or glued to other digits is left alone.
func retimeText(text, oldHHMM, newHHMM string) string {
	oh, om, ok1 := retimeClock(oldHHMM)
	nh, nm, ok2 := retimeClock(newHHMM)
	if !ok1 || !ok2 || (oh == nh && om == nm) {
		return text
	}
	var out strings.Builder
	last := 0
	for _, m := range retimeClockRe.FindAllStringSubmatchIndex(text, -1) {
		g := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return text[m[2*i]:m[2*i+1]]
		}
		start, end := m[0], m[1]
		before := strings.TrimRight(text[:m[6]], " ")
		after := strings.TrimLeft(text[end:], " ")
		if r, _ := utf8.DecodeLastRuneInString(text[:m[6]]); r >= '0' && r <= '9' {
			continue
		}
		if r, _ := utf8.DecodeRuneInString(text[end:]); r >= '0' && r <= '9' {
			continue
		}
		if r, _ := utf8.DecodeLastRuneInString(before); rangeMark(r) {
			continue
		}
		if r, _ := utf8.DecodeRuneInString(after); rangeMark(r) {
			continue
		}
		h, _ := strconv.Atoi(g(3))
		mi, _ := strconv.Atoi(g(4))
		period, ampm := g(1), g(6)
		var repl string
		switch {
		case ampm != "":
			pm := strings.HasPrefix(strings.ToLower(ampm), "p")
			h24 := h % 12
			if pm {
				h24 += 12
			}
			if h24 != oh || mi != om {
				continue
			}
			suffix := "AM"
			if nh >= 12 {
				suffix = "PM"
			}
			if ampm[:1] == strings.ToLower(ampm[:1]) {
				suffix = strings.ToLower(suffix)
			}
			repl = fmt.Sprintf("%s%s%d:%02d%s%s", period, g(2), twelveHour(nh), nm, g(5), suffix)
		case period != "":
			if mi != om || (h != oh && h != twelveHour(oh)) {
				continue
			}
			// The period word goes and the new time is written in 24-hour form: server code writes no Chinese of its own.
			repl = fmt.Sprintf("%d:%02d%s", nh, nm, g(5))
		default:
			if h != oh || mi != om {
				continue
			}
			repl = fmt.Sprintf("%s%d:%02d%s", g(2), nh, nm, g(5))
		}
		out.WriteString(text[last:start])
		out.WriteString(repl)
		last = end
	}
	out.WriteString(text[last:])
	return out.String()
}
