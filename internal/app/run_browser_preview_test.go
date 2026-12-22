package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JackZhao98/tofibot/internal/computer"
)

type previewComputer struct {
	*captureComputer
	observe func(computer.Action)
}

func (p *previewComputer) ActionWithin(_ context.Context, a computer.Action, _ time.Duration) (computer.ActionResult, error) {
	p.observe(a)
	return computer.ActionResult{OK: true, Result: json.RawMessage(`{"image_url":"data:image/jpeg;base64,/9j/2Q==","target_id":"tab","url":"https://private.example/path","url_fragment":"#private-fragment","document_id":"private-doc"}`)}, nil
}

func TestRunBrowserPreview(t *testing.T) {
	s, c, run := captureServer(t)
	calls := 0
	vm := &previewComputer{captureComputer: c}
	s.microVM = vm
	vm.observe = func(a computer.Action) {
		calls++
		if a.Name != "browser.preview" || a.Source != "viewer" || a.BotID != run.BotID || a.RunID != run.ID {
			t.Fatalf("unexpected viewer action %+v", a)
		}
	}
	get := func(want int) {
		t.Helper()
		path := "runs/" + run.ID + "/browser-preview"
		r := httptest.NewRequest(http.MethodGet, "/api/"+path, nil)
		w := httptest.NewRecorder()
		if !s.routeRunBrowserPreview(w, r, path) || w.Code != want {
			t.Fatalf("want %d, got %d %s", want, w.Code, w.Body.String())
		}
		body := w.Body.String()
		if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || strings.Contains(body, "/path") || strings.Contains(body, "private-fragment") || strings.Contains(body, "private-doc") ||
			strings.Contains(body, "private.example") != (want == 200) ||
			strings.Contains(body, "data:image") != (want == 200) || strings.Contains(body, `"target_id":"tab"`) != (want == 200) {
			t.Fatalf("unexpected preview response %s", body)
		}
	}
	get(409)
	if ok, err := s.store.SetRunStatus(run.ID, "running", ""); err != nil || !ok {
		t.Fatalf("start run: %v", err)
	}
	get(409)
	if !s.claimComputerOwner(run.BotID, run.ID) {
		t.Fatal("could not claim desktop")
	}
	lease := s.computerLease(run.BotID)
	lease.Lock()
	get(409)
	lease.Unlock()
	s.store.openSecretWindow(run.ID)
	get(409)
	s.store.closeSecretWindow()
	if calls != 0 {
		t.Fatal("accessed guest without an active owner and free lease")
	}
	get(200)
	setAuto(t, s, autoTracePrivateOrigins, "private.example")
	get(409)
	setAuto(t, s, autoTracePrivateOrigins, "")
	vm.observe = func(computer.Action) { s.releaseComputerOwner(run.BotID, run.ID) }
	get(409)
	if s.ownsComputer(run) {
		t.Fatal("did not simulate loss of ownership during capture")
	}
}

func TestDesktopPreviewNeedsCurrentDesktopUse(t *testing.T) {
	s, c, r := captureServer(t)
	vm := &previewComputer{captureComputer: c}
	s.microVM = vm
	if ok, err := s.store.SetRunStatus(r.ID, "running", ""); err != nil || !ok || !s.claimComputerOwner(r.BotID, r.ID) {
		t.Fatal(err)
	}
	r.Status = "running"
	calls := 0
	vm.observe = func(a computer.Action) {
		calls++
		if a.Name != "desktop.preview" || a.Source != "viewer" || a.RunID != r.ID {
			t.Fatal(a.Name)
		}
	}
	check := func(want bool) {
		t.Helper()
		if _, ok := s.runDesktopFrame(t.Context(), r); ok != want {
			t.Fatalf("preview = %v, want %v", ok, want)
		}
	}
	check(false)
	s.recordDesktopAction(r, "desktop.start", nil)
	check(false)
	s.recordDesktopAction(r, "desktop.mcp", nil)
	check(true)
	s.store.openSecretWindow(r.ID)
	check(false)
	s.store.closeSecretWindow()
	setAuto(t, s, autoTracePrivateOrigins, "private.example")
	check(false)
	setAuto(t, s, autoTracePrivateOrigins, "")
	s.recordDesktopAction(r, "browser.mcp", nil)
	check(false)
	s.recordDesktopAction(r, "desktop.capture", nil)
	s.releaseComputerOwner(r.BotID, r.ID)
	if !s.claimComputerOwner(r.BotID, r.ID) {
		t.Fatal("claim")
	}
	check(false)
	if calls != 1 {
		t.Fatal(calls)
	}
}
