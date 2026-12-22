package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/JackZhao98/tofibot/internal/computer"
)

// This is a viewer observation, never a model tool, saved capture or desktop
// screenshot. A guest without page-only CDP capture cannot serve a preview.
func (s *Server) routeRunBrowserPreview(w http.ResponseWriter, r *http.Request, path string) bool {
	parts := strings.Split(path, "/")
	if len(parts) != 3 || parts[0] != "runs" || (parts[2] != "browser-preview" && parts[2] != "desktop-preview") {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method", "method not allowed")
		return true
	}
	run, err := s.store.GetRun(parts[1])
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "run not found")
		return true
	}
	if parts[2] == "desktop-preview" {
		uri, ok := s.runDesktopFrame(r.Context(), run)
		if !ok {
			writeErr(w, http.StatusConflict, "preview_unavailable", "desktop preview is unavailable")
		} else {
			writeJSON(w, http.StatusOK, map[string]string{"image_url": uri})
		}
		return true
	}
	frame, ok := s.runBrowserFrame(r.Context(), run)
	if !ok {
		writeErr(w, http.StatusConflict, "preview_unavailable", "browser preview is unavailable")
		return true
	}
	// Never hold the desktop lease while writing to a slow client.
	writeJSON(w, http.StatusOK, map[string]string{"image_url": frame.ImageURL, "target_id": frame.TargetID, "host": frame.host})
	return true
}

type runBrowserPreviewFrame struct {
	host       string
	TargetID   string `json:"target_id"`
	DocumentID string `json:"document_id"`
	Fragment   string `json:"url_fragment"`
	ImageURL   string `json:"image_url"`
	URL        string `json:"url"`
}

func (s *Server) runBrowserFrame(parent context.Context, run Run) (runBrowserPreviewFrame, bool) {
	vm := s.computer()
	if vm == nil || run.Status != "running" || !s.ownsComputer(run) || s.store.holdsPendingTakeover(run.ID) || s.store.secretWindowOpen() {
		return runBrowserPreviewFrame{}, false
	}
	// Skip a frame instead of queuing behind a tool or delaying a handback.
	lease := s.computerLease(run.BotID)
	if !lease.TryLock() {
		return runBrowserPreviewFrame{}, false
	}
	defer lease.Unlock()
	if !s.ownsComputer(run) {
		return runBrowserPreviewFrame{}, false
	}
	frame, ok := s.browserPreviewLocked(parent, run, false)
	if !ok {
		return runBrowserPreviewFrame{}, false
	}
	page, parseErr := url.Parse(frame.URL)
	current, err := s.store.GetRun(run.ID)
	if parseErr != nil || page.Hostname() == "" || (page.Scheme != "http" && page.Scheme != "https") ||
		err != nil || current.Status != "running" || current.BotID != run.BotID || !s.ownsComputer(current) ||
		s.computer() != vm || s.store.holdsPendingTakeover(run.ID) || s.traceRedaction(frame.URL, true) != "" || parent.Err() != nil {
		return runBrowserPreviewFrame{}, false
	}
	frame.host = page.Hostname()
	return frame, true
}

// The caller holds the desktop lease and checks ownership. A handover checks
// only the focus metadata, even when trace recording is disabled.
func (s *Server) browserPreviewLocked(parent context.Context, run Run, metadataOnly bool) (runBrowserPreviewFrame, bool) {
	vm := s.computer()
	if vm == nil {
		return runBrowserPreviewFrame{}, false
	}
	slot := s.slotFor(vm.ID())
	if slot == nil || slot.provider != vm || s.computerAdmission() != nil {
		return runBrowserPreviewFrame{}, false
	}
	const limit = 2 * time.Second
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	callCtx, end, err := slot.begin(ctx, false)
	if err != nil {
		return runBrowserPreviewFrame{}, false
	}
	defer end()
	args := json.RawMessage("{}")
	if metadataOnly {
		args = json.RawMessage(`{"metadata_only":true}`)
	}
	result, err := vm.ActionWithin(callCtx, computer.Action{
		Name: "browser.preview", Source: "viewer", RunID: run.ID, BotID: run.BotID, Args: args,
	}, limit)
	var frame runBrowserPreviewFrame
	if err != nil || !result.OK || len(result.Result) > 1<<20 || json.Unmarshal(result.Result, &frame) != nil ||
		frame.TargetID == "" || s.computer() != vm || callCtx.Err() != nil {
		return runBrowserPreviewFrame{}, false
	}
	if metadataOnly {
		return frame, frame.DocumentID != "" && frame.ImageURL == ""
	}
	return frame, strings.HasPrefix(frame.ImageURL, "data:image/jpeg;base64,")
}

// A browser-only session cannot be upgraded to a screen stream by changing
// the endpoint. Never sample a personal computer or a human takeover. A
// whole screen cannot establish the origin of every window on it.
func (s *Server) runDesktopFrame(parent context.Context, run Run) (string, bool) {
	vm := s.computer()
	eligible := func() bool {
		s.computerOwnerMu.Lock()
		active := s.desktopPreviewRun == run.ID && s.computerOwners[run.BotID] == run.ID
		s.computerOwnerMu.Unlock()
		return active && s.computer() == vm && !s.store.holdsPendingTakeover(run.ID) && s.traceRedaction("", false) == ""
	}
	if vm == nil || run.Status != "running" || !eligible() {
		return "", false
	}
	lease := s.computerLease(run.BotID)
	if !lease.TryLock() {
		return "", false
	}
	defer lease.Unlock()
	slot := s.slotFor(vm.ID())
	if slot == nil || slot.provider != vm || s.computerAdmission() != nil || !eligible() {
		return "", false
	}
	const limit = 2 * time.Second
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	callCtx, end, err := slot.begin(ctx, false)
	if err != nil {
		return "", false
	}
	defer end()
	result, err := vm.ActionWithin(callCtx, computer.Action{Name: "desktop.preview", Source: "viewer", RunID: run.ID, BotID: run.BotID, Args: json.RawMessage("{}")}, limit)
	if err != nil || !result.OK || len(result.Result) > 1<<20 {
		return "", false
	}
	_, uri, ok := captureResultFields(string(result.Result))
	current, err := s.store.GetRun(run.ID)
	if !ok || !strings.HasPrefix(uri, "data:image/jpeg;base64,") || err != nil || current.BotID != run.BotID || current.Status != "running" || callCtx.Err() != nil || !eligible() {
		return "", false
	}
	return uri, true
}
