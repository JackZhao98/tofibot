package app

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// A schedule's title, description and task text often state its clock time ("每天早上 6:00", "every day at 6:00 AM"). A timing edit
// from the form changes only daily_time, so that text went on stating the old time on the card and to the model (a 6:00 task ran at
// 19:14 for 47 days under a card that said 6:00). retimeText rewrites the old wall-clock time in such text to the new one.

var (
	retimeZh = regexp.MustCompile(`(凌晨|早上|早晨|上午|中午|下午|傍晚|晚上)?(\s*)(\d{1,2})[:：](\d{2})(\s*[AaPp]\.?[Mm])?`)
	retimeEn = regexp.MustCompile(`(?i)\b(\d{1,2}):(\d{2})(\s*)(a\.?m\.?|p\.?m\.?)?`)
)

func retimeClock(hhmm string) (int, int, bool) {
	h, m, ok := strings.Cut(hhmm, ":")
	if !ok {
		return 0, 0, false
	}
	hi, e1 := strconv.Atoi(h)
	mi, e2 := strconv.Atoi(m)
	return hi, mi, e1 == nil && e2 == nil && hi >= 0 && hi < 24 && mi >= 0 && mi < 60
}

func zhPeriod(h int) string {
	switch {
	case h < 5:
		return "凌晨"
	case h < 9:
		return "早上"
	case h < 12:
		return "上午"
	case h < 13:
		return "中午"
	case h < 18:
		return "下午"
	default:
		return "晚上"
	}
}

// retimeText replaces mentions of the old clock time oldHHMM with newHHMM, keeping each mention's style: a Chinese period word
// is recomputed for the new hour, a 12-hour AM/PM time stays 12-hour, a bare 24-hour time stays 24-hour.
func retimeText(text, oldHHMM, newHHMM string) string {
	oh, om, ok1 := retimeClock(oldHHMM)
	nh, nm, ok2 := retimeClock(newHHMM)
	if !ok1 || !ok2 || (oh == nh && om == nm) {
		return text
	}
	twelve := func(h int) int {
		if h%12 == 0 {
			return 12
		}
		return h % 12
	}
	// English 12-hour mentions first ("6:00 AM"), so the Chinese pass does not see them as bare times.
	text = retimeEn.ReplaceAllStringFunc(text, func(s string) string {
		g := retimeEn.FindStringSubmatch(s)
		if g[4] == "" {
			return s
		}
		h, _ := strconv.Atoi(g[1])
		mi, _ := strconv.Atoi(g[2])
		pm := strings.HasPrefix(strings.ToLower(g[4]), "p")
		h24 := h % 12
		if pm {
			h24 += 12
		}
		if h24 != oh || mi != om {
			return s
		}
		suffix := "AM"
		if nh >= 12 {
			suffix = "PM"
		}
		if strings.ToLower(g[4][:1]) == g[4][:1] {
			suffix = strings.ToLower(suffix)
		}
		return fmt.Sprintf("%d:%02d%s%s", twelve(nh), nm, g[3], suffix)
	})
	return retimeZh.ReplaceAllStringFunc(text, func(s string) string {
		g := retimeZh.FindStringSubmatch(s)
		if g[5] != "" {
			return s // a 12-hour time: the English pass owns it
		}
		h, _ := strconv.Atoi(g[3])
		mi, _ := strconv.Atoi(g[4])
		if mi != om || !(h == oh || (g[1] != "" && oh > 12 && h == oh-12)) {
			return s
		}
		if g[1] == "" {
			return fmt.Sprintf("%s%d:%02d", g[2], nh, nm)
		}
		return fmt.Sprintf("%s%s%d:%02d", zhPeriod(nh), g[2], nh, nm)
	})
}
