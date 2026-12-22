package guest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const previewTestBot = "00000000-0000-4000-8000-000000000001"

type previewCDP struct {
	mu            sync.Mutex
	url           string
	loader        string
	fragment      string
	focused       bool
	change        string
	clip          map[string]any
	captureParams map[string]any
	server        *httptest.Server
	port          int
}

func newPreviewCDP(t *testing.T) *previewCDP {
	t.Helper()
	f := &previewCDP{url: "https://example.test/start", loader: "loader-1", focused: true}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	u, err := url.Parse(f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	f.port, err = strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *previewCDP) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/json/list" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[ {"id":"target-1","type":"page"} ]`))
		return
	}
	if r.URL.Path != "/devtools/page/target-1" {
		http.NotFound(w, r)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx := r.Context()
	for {
		var request struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := wsjson.Read(ctx, conn, &request); err != nil {
			return
		}
		result := f.answer(request.Method, request.Params)
		if err := wsjson.Write(ctx, conn, map[string]any{"id": request.ID, "result": result}); err != nil {
			return
		}
	}
}

func (f *previewCDP) answer(method string, params map[string]any) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch method {
	case "Page.createIsolatedWorld":
		if params["frameId"] == "main" && params["worldName"] != "" {
			return map[string]any{"executionContextId": 47}
		}
		return map[string]any{}
	case "Runtime.evaluate":
		if params["contextId"] != float64(47) {
			return map[string]any{}
		}
		return map[string]any{"result": map[string]any{"value": map[string]any{
			"visibility_state": map[bool]string{true: "visible", false: "hidden"}[f.focused], "has_focus": f.focused,
		}}}
	case "Page.getFrameTree":
		return map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "main", "loaderId": f.loader, "url": f.url, "urlFragment": f.fragment}}}
	case "Page.getLayoutMetrics":
		return map[string]any{"cssVisualViewport": map[string]any{"pageX": 12, "pageY": 950, "clientWidth": 1280, "clientHeight": 800}}
	case "Page.captureScreenshot":
		f.captureParams = params
		clip, _ := params["clip"].(map[string]any)
		f.clip = clip
		switch f.change {
		case "focus":
			f.focused = false
		case "navigation":
			f.url, f.loader = "https://example.test/changed", "loader-2"
		case "fragment":
			f.fragment = "#another-route"
		}
		return map[string]any{"data": "/9j/2Q=="}
	default:
		return map[string]any{}
	}
}

func (f *previewCDP) serverService() *Service {
	d := &desktop{remotePort: f.port, readyClosed: true}
	return &Service{sharedDesktop: d}
}

func TestBrowserPreviewViewerActionAndClip(t *testing.T) {
	f := newPreviewCDP(t)
	s := f.serverService()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := s.action(ctx, ActionRequest{BotID: previewTestBot, Action: "browser.preview", Source: ActionSourceViewer, Args: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	result, ok := out.(map[string]any)
	if !ok || result["target_id"] != "target-1" || result["url"] != "https://example.test/start" || result["image_url"] != "data:image/jpeg;base64,/9j/2Q==" {
		t.Fatalf("preview result = %#v", out)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.clip == nil || f.clip["x"] != float64(12) || f.clip["y"] != float64(950) || f.clip["width"] != float64(1280) || f.clip["height"] != float64(800) || f.clip["scale"] != float64(0.75) {
		t.Fatalf("clip = %#v", f.clip)
	}
	if f.captureParams["captureBeyondViewport"] != false || f.captureParams["format"] != "jpeg" || f.captureParams["quality"] != float64(60) {
		t.Fatalf("capture params = %#v", f.captureParams)
	}
}

func TestBrowserPreviewRejectsNonViewerAndUnstartedDesktop(t *testing.T) {
	s := &Service{}
	_, err := s.action(context.Background(), ActionRequest{BotID: previewTestBot, Action: "browser.preview", Source: ActionSourceModel, Args: json.RawMessage(`{}`)})
	if err == nil || !strings.Contains(err.Error(), "only to the viewer") {
		t.Fatalf("model source error = %v", err)
	}
	_, err = s.action(context.Background(), ActionRequest{BotID: previewTestBot, Action: "browser.preview", Source: ActionSourceViewer, Args: json.RawMessage(`{}`)})
	if err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("unstarted viewer error = %v", err)
	}
}

func TestBrowserPreviewMetadataDoesNotCapture(t *testing.T) {
	f := newPreviewCDP(t)
	f.mu.Lock()
	f.fragment = "#signin"
	f.mu.Unlock()
	out, err := f.serverService().action(context.Background(), ActionRequest{BotID: previewTestBot, Action: "browser.preview", Source: ActionSourceViewer, Args: json.RawMessage(`{"metadata_only":true}`)})
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	result := out.(map[string]any)
	if f.captureParams != nil || result["image_url"] != nil || result["document_id"] != "loader-1" || result["target_id"] != "target-1" || result["url"] != f.url || result["url_fragment"] != f.fragment {
		t.Fatalf("metadata = %#v, screenshot = %#v", result, f.captureParams)
	}
}

func TestBrowserPreviewRejectsFocusOrNavigationChange(t *testing.T) {
	for _, change := range []string{"focus", "navigation", "fragment"} {
		t.Run(change, func(t *testing.T) {
			f := newPreviewCDP(t)
			f.mu.Lock()
			f.change = change
			f.mu.Unlock()
			s := f.serverService()
			_, err := s.action(context.Background(), ActionRequest{BotID: previewTestBot, Action: "browser.preview", Source: ActionSourceViewer, Args: json.RawMessage(`{}`)})
			if err == nil || (!strings.Contains(err.Error(), "changed") && !strings.Contains(err.Error(), "focus")) {
				t.Fatalf("%s change error = %v", change, err)
			}
		})
	}
}
