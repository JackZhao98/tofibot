package app

import "strings"

// The surface an approval-guarded action would run on. The approval card must
// name it: a click on the Bot computer, in a Mac's isolated built-in browser
// and on a Mac's real desktop look alike in the card's Bot-written wording,
// but they are very different things to approve. The surface is decided by
// the server where the action is guarded, never by the model: guardAction
// remembers it against the run and the exact label the model must put in
// request_approval's target, and the card carries it from there (the same
// binding the extension/settings facts use).
const (
	surfaceBotComputer = "bot_computer" // the Bot computer (VM): its Chrome and desktop
	surfaceMacBrowser  = "mac_browser"  // a Mac's built-in browser, isolated sign-ins
	surfaceMacDesktop  = "mac_desktop"  // a Mac's real desktop, files and commands
)

// ApprovalSurface is the server-verified surface of an approval card.
// Computer names the Mac for the Mac surfaces; it is empty for the Bot
// computer. request_approval cannot set it.
type ApprovalSurface struct {
	Kind     string `json:"kind"` // surfaceBotComputer, surfaceMacBrowser or surfaceMacDesktop
	Computer string `json:"computer,omitempty"`
}

// approvalSurfaceOf reads the surface an actionReview declares.
func approvalSurfaceOf(a actionReview) (ApprovalSurface, bool) {
	switch a.Surface {
	case surfaceBotComputer, surfaceMacBrowser, surfaceMacDesktop:
		return ApprovalSurface{Kind: a.Surface, Computer: strings.TrimSpace(a.Computer)}, true
	}
	return ApprovalSurface{}, false
}

// surfacePhrase names a surface for the model, in the refusal that tells it
// to ask. The card shows the same surface from the server's own record.
func surfacePhrase(s ApprovalSurface) string {
	switch s.Kind {
	case surfaceMacBrowser:
		if s.Computer != "" {
			return "the built-in browser (isolated sign-ins) on " + s.Computer
		}
		return "a Mac's built-in browser (isolated sign-ins)"
	case surfaceMacDesktop:
		if s.Computer != "" {
			return "the real desktop of " + s.Computer
		}
		return "a Mac's real desktop"
	default:
		return "the Bot computer"
	}
}

// rememberApprovalSurface keeps the surface of a refused action until the
// card for its label is created in the same run. One label can be guarded on
// more than one surface in a run (the approval claim itself matches by
// label), so every distinct surface is kept and the card shows them all
// rather than guessing which one the person is approving.
func (s *Server) rememberApprovalSurface(r Run, label string, surface ApprovalSurface) {
	if approvalLabel(label) == "" {
		return
	}
	key := r.ID + "\x00" + approvalLabel(label)
	for {
		v, ok := s.approvalSurfaces.Load(key)
		if !ok {
			// A pointer, so CompareAndSwap can compare the old value.
			if _, loaded := s.approvalSurfaces.LoadOrStore(key, &[]ApprovalSurface{surface}); !loaded {
				return
			}
			continue
		}
		current := *v.(*[]ApprovalSurface)
		for _, have := range current {
			if have == surface {
				return
			}
		}
		next := append(append([]ApprovalSurface{}, current...), surface)
		if s.approvalSurfaces.CompareAndSwap(key, v, &next) {
			return
		}
	}
}

// approvalSurfacesForTarget returns the surfaces the server recorded for an
// approval target in this run, or nil when the target names no guarded
// action the server refused.
func (s *Server) approvalSurfacesForTarget(r Run, target string) []ApprovalSurface {
	if v, ok := s.approvalSurfaces.Load(r.ID + "\x00" + approvalLabel(target)); ok {
		return *v.(*[]ApprovalSurface)
	}
	return nil
}

// computerDisplayName names a paired computer for a card or a refusal. An
// unknown id or a missing store leaves it unnamed; the surface kind still
// tells the person which machine class they are approving.
func (s *Server) computerDisplayName(id string) string {
	if s.store == nil || id == "" {
		return ""
	}
	if row, err := s.store.computerRow(id); err == nil {
		return oneLine(row.Name, 60)
	}
	return ""
}
