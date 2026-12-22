package guest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// A preview needs several observations per frame. Keep them on one connection
// to the selected tab, without launching a subprocess per CDP command.
type previewTab struct {
	conn *websocket.Conn
	id   string
	seq  int
}

func (t *previewTab) command(ctx context.Context, method string, params any, out any) error {
	t.seq++
	if err := wsjson.Write(ctx, t.conn, map[string]any{"id": t.seq, "method": method, "params": params}); err != nil {
		return err
	}
	for {
		var response struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		if err := wsjson.Read(ctx, t.conn, &response); err != nil {
			return err
		}
		if response.ID == t.seq {
			return json.Unmarshal(response.Result, out)
		}
	}
}

func (t *previewTab) focused(ctx context.Context) (bool, error) {
	// Read native visibility/focus from an isolated world. Page scripts can
	// override document.hasFocus in the main world.
	doc, err := t.document(ctx)
	if err != nil || doc.ID == "" {
		return false, errors.New("browser frame unavailable")
	}
	var world struct {
		ID int `json:"executionContextId"`
	}
	if err := t.command(ctx, "Page.createIsolatedWorld", map[string]any{"frameId": doc.ID, "worldName": "tofi-preview"}, &world); err != nil || world.ID == 0 {
		return false, errors.New("browser focus unavailable")
	}
	var state struct {
		Result struct {
			Value struct {
				Visible string `json:"visibility_state"`
				Focused bool   `json:"has_focus"`
			} `json:"value"`
		} `json:"result"`
	}
	err = t.command(ctx, "Runtime.evaluate", map[string]any{
		"contextId":     world.ID,
		"expression":    "({visibility_state:document.visibilityState,has_focus:document.hasFocus()})",
		"returnByValue": true,
	}, &state)
	return state.Result.Value.Visible == "visible" && state.Result.Value.Focused, err
}

type previewDocument struct {
	ID       string `json:"id"`
	Loader   string `json:"loaderId"`
	URL      string `json:"url"`
	Fragment string `json:"urlFragment"`
}

// Take the URL from Chrome, not from script running inside the page.
func (t *previewTab) document(ctx context.Context) (previewDocument, error) {
	var tree struct {
		Root struct {
			Frame previewDocument `json:"frame"`
		} `json:"frameTree"`
	}
	err := t.command(ctx, "Page.getFrameTree", struct{}{}, &tree)
	return tree.Root.Frame, err
}

func (s *Service) browserPreview(ctx context.Context, botID string, metadataOnly bool) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	d, err := s.currentDesktop(ctx, botID)
	if err != nil {
		return nil, err
	}
	body, err := chromeHTTP(ctx, d, http.MethodGet, "/json/list")
	if err != nil {
		return nil, err
	}
	var targets []struct{ ID, Type string }
	if err := json.Unmarshal(body, &targets); err != nil {
		return nil, err
	}
	var selected *previewTab
	for _, target := range targets {
		if target.Type != "page" || target.ID == "" {
			continue
		}
		// Construct the loopback endpoint from the desktop port. Never dial
		// a host supplied in a target descriptor or follow a redirect.
		endpoint := fmt.Sprintf("ws://127.0.0.1:%d/devtools/page/%s", d.remotePort, url.PathEscape(target.ID))
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		conn, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPClient: client})
		if err != nil {
			return nil, err
		}
		conn.SetReadLimit(1 << 20)
		tab := &previewTab{conn: conn, id: target.ID}
		focused, err := tab.focused(ctx)
		if err != nil || !focused {
			conn.CloseNow()
			if err != nil {
				return nil, err
			}
			continue
		}
		defer conn.CloseNow()
		if selected != nil {
			return nil, rejectedf("multiple focused pages")
		}
		selected = tab
	}
	if selected == nil {
		return nil, rejectedf("no focused page")
	}
	before, err := selected.document(ctx)
	if err != nil || before.Loader == "" || before.URL == "" {
		return nil, errors.New("browser document unavailable")
	}
	// CDP reports a hash route separately from the URL, even for a same-
	// document navigation. Keep it separate from the URL used by traces.
	result := map[string]any{"target_id": selected.id, "document_id": before.Loader, "url": before.URL, "url_fragment": before.Fragment}
	if !metadataOnly {
		data, err := selected.screenshot(ctx)
		if err != nil {
			return nil, err
		}
		result["image_url"] = "data:image/jpeg;base64," + data
	}
	if focused, err := selected.focused(ctx); err != nil || !focused {
		return nil, rejectedf("browser focus changed during preview")
	}
	after, err := selected.document(ctx)
	if err != nil || before != after {
		return nil, rejectedf("browser document changed during preview")
	}
	return result, nil
}

func (selected *previewTab) screenshot(ctx context.Context) (string, error) {
	var metrics struct {
		Viewport struct{ PageX, PageY, ClientWidth, ClientHeight float64 } `json:"cssVisualViewport"`
	}
	if err := selected.command(ctx, "Page.getLayoutMetrics", struct{}{}, &metrics); err != nil {
		return "", err
	}
	v := metrics.Viewport
	if v.ClientWidth <= 0 || v.ClientHeight <= 0 {
		return "", errors.New("browser viewport unavailable")
	}
	var shot struct {
		Data string `json:"data"`
	}
	if err := selected.command(ctx, "Page.captureScreenshot", map[string]any{
		"format": "jpeg", "quality": 60, "fromSurface": true, "captureBeyondViewport": false,
		"clip": map[string]any{"x": v.PageX, "y": v.PageY, "width": v.ClientWidth, "height": v.ClientHeight, "scale": min(1, 960/v.ClientWidth)},
	}, &shot); err != nil {
		return "", err
	}
	if shot.Data == "" {
		return "", errors.New("browser image unavailable")
	}
	return shot.Data, nil
}
