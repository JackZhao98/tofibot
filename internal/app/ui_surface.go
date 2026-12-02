package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// A UI surface is declarative data against a catalog the client owns. It never
// carries markup or script; an unknown component or property is rejected here
// so the client can render every stored surface without guessing.
//
// This is a subset of the A2UI model: a type-tagged component list with
// client-owned rendering and an explicit action that returns user input. The
// flat id tree, the data model binding and incremental surface updates are
// left out because a surface here is written once by one tool call.
const (
	uiMaxBlocks   = 8
	uiMaxRows     = 60
	uiMaxColumns  = 12
	uiMaxOptions  = 40
	uiMaxSeries   = 6
	uiMaxPoints   = 240
	uiMaxText     = 600
	uiMaxSpecSize = 48 * 1024
)

type uiSurface struct {
	Title      string            `json:"title,omitempty"`
	Components []json.RawMessage `json:"components"`
}

type uiTable struct {
	Type    string       `json:"type"`
	Caption string       `json:"caption,omitempty"`
	Columns []uiColumn   `json:"columns"`
	Rows    [][]uiScalar `json:"rows"`
}

type uiColumn struct {
	Label string `json:"label"`
	Align string `json:"align,omitempty"`
}

// uiScalar is a table or comparison cell: text or a number, kept as given.
type uiScalar struct{ v any }

func (c *uiScalar) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch v.(type) {
	case string, float64, nil:
		c.v = v
		return nil
	}
	return errors.New("cells must be text or numbers")
}
func (c uiScalar) MarshalJSON() ([]byte, error) { return json.Marshal(c.v) }
func (c uiScalar) text() string {
	switch x := c.v.(type) {
	case string:
		return x
	case float64:
		return fmt.Sprint(x)
	}
	return ""
}

type uiKeyValue struct {
	Type  string   `json:"type"`
	Items []uiPair `json:"items"`
}
type uiPair struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type uiChoice struct {
	Type        string     `json:"type"`
	ID          string     `json:"id"`
	Prompt      string     `json:"prompt,omitempty"`
	Mode        string     `json:"mode"`
	Options     []uiOption `json:"options"`
	SubmitLabel string     `json:"submit_label,omitempty"`
}
type uiOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type uiChart struct {
	Type   string     `json:"type"`
	Kind   string     `json:"kind"`
	Title  string     `json:"title,omitempty"`
	XLabel string     `json:"x_label,omitempty"`
	YLabel string     `json:"y_label,omitempty"`
	Series []uiSeries `json:"series"`
}
type uiSeries struct {
	Name   string    `json:"name"`
	Points []uiPoint `json:"points"`
}
type uiPoint struct {
	X string  `json:"x"`
	Y float64 `json:"y"`
}

type uiChecklist struct {
	Type  string        `json:"type"`
	Title string        `json:"title,omitempty"`
	Items []uiCheckItem `json:"items"`
}
type uiCheckItem struct {
	Label string `json:"label"`
	State string `json:"state"`
	Note  string `json:"note,omitempty"`
}

type uiComparison struct {
	Type    string      `json:"type"`
	Caption string      `json:"caption,omitempty"`
	Options []uiCompOpt `json:"options"`
	Rows    []uiCompRow `json:"rows"`
}
type uiCompOpt struct {
	Name      string `json:"name"`
	Recommend bool   `json:"recommended,omitempty"`
}
type uiCompRow struct {
	Label  string     `json:"label"`
	Values []uiScalar `json:"values"`
}

func strictDecode(raw []byte, into any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		return err
	}
	if d.More() {
		return errors.New("unexpected trailing data")
	}
	return nil
}

func uiText(label, v string, required bool) error {
	if required && strings.TrimSpace(v) == "" {
		return fmt.Errorf("%s is required", label)
	}
	if utf8.RuneCountInString(v) > uiMaxText {
		return fmt.Errorf("%s exceeds %d characters", label, uiMaxText)
	}
	return nil
}

func oneOf(label, v string, allowed ...string) error {
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return fmt.Errorf("%s must be one of %s", label, strings.Join(allowed, ", "))
}

// normalizeUISurface validates a surface and returns its canonical JSON and a
// plain-text rendering. The text is what the model and any text-only client
// see, so it carries every value the card shows.
func normalizeUISurface(raw json.RawMessage) (json.RawMessage, string, error) {
	if len(raw) == 0 || len(raw) > uiMaxSpecSize {
		return nil, "", fmt.Errorf("spec is required and must be at most %d bytes", uiMaxSpecSize)
	}
	var s uiSurface
	if err := strictDecode(raw, &s); err != nil {
		return nil, "", fmt.Errorf("spec: %w", err)
	}
	if err := uiText("title", s.Title, false); err != nil {
		return nil, "", err
	}
	if len(s.Components) == 0 || len(s.Components) > uiMaxBlocks {
		return nil, "", fmt.Errorf("components must hold 1 to %d entries", uiMaxBlocks)
	}
	var text strings.Builder
	if s.Title != "" {
		text.WriteString(s.Title + "\n")
	}
	out := make([]any, 0, len(s.Components))
	choiceIDs := map[string]bool{}
	for i, rawBlock := range s.Components {
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(rawBlock, &head); err != nil {
			return nil, "", fmt.Errorf("components[%d]: %w", i, err)
		}
		block, err := normalizeUIBlock(head.Type, rawBlock, &text, choiceIDs)
		if err != nil {
			return nil, "", fmt.Errorf("components[%d] (%s): %w", i, head.Type, err)
		}
		out = append(out, block)
	}
	canon, err := json.Marshal(map[string]any{"title": s.Title, "components": out})
	if err != nil {
		return nil, "", err
	}
	return canon, strings.TrimSpace(text.String()), nil
}

func normalizeUIBlock(kind string, raw []byte, text *strings.Builder, choiceIDs map[string]bool) (any, error) {
	switch kind {
	case "table":
		var b uiTable
		if err := strictDecode(raw, &b); err != nil {
			return nil, err
		}
		if len(b.Columns) == 0 || len(b.Columns) > uiMaxColumns || len(b.Rows) > uiMaxRows {
			return nil, fmt.Errorf("a table holds 1 to %d columns and at most %d rows", uiMaxColumns, uiMaxRows)
		}
		if err := uiText("caption", b.Caption, false); err != nil {
			return nil, err
		}
		heads := make([]string, len(b.Columns))
		for i, c := range b.Columns {
			if err := uiText("column label", c.Label, true); err != nil {
				return nil, err
			}
			if c.Align != "" {
				if err := oneOf("align", c.Align, "start", "end"); err != nil {
					return nil, err
				}
			}
			heads[i] = c.Label
		}
		text.WriteString(strings.Join(heads, " | ") + "\n")
		for _, row := range b.Rows {
			if len(row) != len(b.Columns) {
				return nil, errors.New("every row needs one cell per column")
			}
			cells := make([]string, len(row))
			for i, c := range row {
				cells[i] = c.text()
				if err := uiText("cell", cells[i], false); err != nil {
					return nil, err
				}
			}
			text.WriteString(strings.Join(cells, " | ") + "\n")
		}
		return b, nil
	case "key_value":
		var b uiKeyValue
		if err := strictDecode(raw, &b); err != nil {
			return nil, err
		}
		if len(b.Items) == 0 || len(b.Items) > uiMaxRows {
			return nil, fmt.Errorf("key_value holds 1 to %d items", uiMaxRows)
		}
		for _, it := range b.Items {
			if err := uiText("label", it.Label, true); err != nil {
				return nil, err
			}
			if err := uiText("value", it.Value, false); err != nil {
				return nil, err
			}
			text.WriteString(it.Label + ": " + it.Value + "\n")
		}
		return b, nil
	case "choice":
		var b uiChoice
		if err := strictDecode(raw, &b); err != nil {
			return nil, err
		}
		if err := oneOf("mode", b.Mode, "single", "multi"); err != nil {
			return nil, err
		}
		if strings.TrimSpace(b.ID) == "" || len(b.ID) > 64 || choiceIDs[b.ID] {
			return nil, errors.New("id is required, at most 64 bytes and unique in the surface")
		}
		choiceIDs[b.ID] = true
		if len(b.Options) < 2 || len(b.Options) > uiMaxOptions {
			return nil, fmt.Errorf("a choice holds 2 to %d options", uiMaxOptions)
		}
		for _, f := range [][2]string{{"prompt", b.Prompt}, {"submit_label", b.SubmitLabel}} {
			if err := uiText(f[0], f[1], false); err != nil {
				return nil, err
			}
		}
		seen := map[string]bool{}
		text.WriteString(b.Prompt + " (choice " + b.ID + ", " + b.Mode + ")\n")
		for _, o := range b.Options {
			if strings.TrimSpace(o.ID) == "" || len(o.ID) > 64 || seen[o.ID] {
				return nil, errors.New("option ids are required, at most 64 bytes and unique")
			}
			seen[o.ID] = true
			if err := uiText("option label", o.Label, true); err != nil {
				return nil, err
			}
			if err := uiText("option description", o.Description, false); err != nil {
				return nil, err
			}
			text.WriteString("- " + o.ID + ": " + o.Label + "\n")
		}
		return b, nil
	case "chart":
		var b uiChart
		if err := strictDecode(raw, &b); err != nil {
			return nil, err
		}
		if err := oneOf("kind", b.Kind, "line", "bar"); err != nil {
			return nil, err
		}
		if len(b.Series) == 0 || len(b.Series) > uiMaxSeries {
			return nil, fmt.Errorf("a chart holds 1 to %d series", uiMaxSeries)
		}
		for _, f := range [][2]string{{"title", b.Title}, {"x_label", b.XLabel}, {"y_label", b.YLabel}} {
			if err := uiText(f[0], f[1], false); err != nil {
				return nil, err
			}
		}
		text.WriteString("Chart (" + b.Kind + ") " + b.Title + "\n")
		for _, s := range b.Series {
			if err := uiText("series name", s.Name, true); err != nil {
				return nil, err
			}
			if len(s.Points) == 0 || len(s.Points) > uiMaxPoints {
				return nil, fmt.Errorf("a series holds 1 to %d points", uiMaxPoints)
			}
			pts := make([]string, len(s.Points))
			for i, p := range s.Points {
				if err := uiText("point x", p.X, true); err != nil {
					return nil, err
				}
				pts[i] = fmt.Sprintf("%s=%v", p.X, p.Y)
			}
			text.WriteString(s.Name + ": " + strings.Join(pts, ", ") + "\n")
		}
		return b, nil
	case "checklist":
		var b uiChecklist
		if err := strictDecode(raw, &b); err != nil {
			return nil, err
		}
		if len(b.Items) == 0 || len(b.Items) > uiMaxRows {
			return nil, fmt.Errorf("a checklist holds 1 to %d items", uiMaxRows)
		}
		if err := uiText("title", b.Title, false); err != nil {
			return nil, err
		}
		for _, it := range b.Items {
			if err := uiText("item label", it.Label, true); err != nil {
				return nil, err
			}
			if err := uiText("note", it.Note, false); err != nil {
				return nil, err
			}
			if err := oneOf("state", it.State, "done", "active", "pending"); err != nil {
				return nil, err
			}
			text.WriteString("[" + it.State + "] " + it.Label + "\n")
		}
		return b, nil
	case "comparison":
		var b uiComparison
		if err := strictDecode(raw, &b); err != nil {
			return nil, err
		}
		if len(b.Options) < 2 || len(b.Options) > 5 || len(b.Rows) == 0 || len(b.Rows) > uiMaxRows {
			return nil, fmt.Errorf("a comparison holds 2 to 5 options and 1 to %d rows", uiMaxRows)
		}
		if err := uiText("caption", b.Caption, false); err != nil {
			return nil, err
		}
		names := make([]string, len(b.Options))
		for i, o := range b.Options {
			if err := uiText("option name", o.Name, true); err != nil {
				return nil, err
			}
			names[i] = o.Name
		}
		text.WriteString(strings.Join(names, " | ") + "\n")
		for _, r := range b.Rows {
			if err := uiText("row label", r.Label, true); err != nil {
				return nil, err
			}
			if len(r.Values) != len(b.Options) {
				return nil, errors.New("every row needs one value per option")
			}
			vals := make([]string, len(r.Values))
			for i, v := range r.Values {
				vals[i] = v.text()
				if err := uiText("value", vals[i], false); err != nil {
					return nil, err
				}
			}
			text.WriteString(r.Label + ": " + strings.Join(vals, " | ") + "\n")
		}
		return b, nil
	}
	return nil, errors.New("unknown component type")
}

const showUIDescription = "Show structured information to the human as a card built from a fixed catalog of components: table, key_value, choice, chart, checklist, comparison. The client renders it; you never write markup, and the shape of spec is in its parameter description. Use it when a table, chart, checklist or comparison reads better than prose, or when the person should pick from options. Display-only except choice: the selection stays on the person's screen until they press submit, then arrives as their next message. This call does not wait for it, so finish your turn after showing a choice. Do not repeat the card content in prose."

const showUISpecDescription = "{title?, components:[1 to 8 objects, each with a type]}. " +
	"table {columns:[{label,align?:start|end}], rows:[[cell,...]], caption?}; " +
	"key_value {items:[{label,value}]}; " +
	"choice {id, mode:single|multi, prompt?, options:[{id,label,description?}], submit_label?}; " +
	"chart {kind:line|bar, title?, x_label?, y_label?, series:[{name, points:[{x:text, y:number}]}]}; " +
	"checklist {title?, items:[{label, state:done|active|pending, note?}]}; " +
	"comparison {caption?, options:[{name, recommended?}], rows:[{label, values:[cell,...]}]}. Cells are text or numbers. Unknown types or properties are rejected."

func (s *Server) uiSurfaceTools(c Conversation, r Run) []Tool {
	return []Tool{{Name: "show_ui", Description: showUIDescription, Parameters: objectSchema(map[string]any{
		"spec": map[string]any{"type": "object", "description": showUISpecDescription},
	}, []string{"spec"}), Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
		if err := requireHumanPresent(c); err != nil {
			return "", err
		}
		var in struct {
			Spec json.RawMessage `json:"spec"`
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return "", errors.New("invalid arguments")
		}
		card := DisplayCard{Type: "ui", Spec: in.Spec}
		message, err := s.store.AddDisplayCard(ctx, c.ID, r, card)
		if err != nil {
			return "", err
		}
		return "Displayed card " + message.ID + " to the user. It did not perform any action. A choice's answer arrives as the user's next message.", nil
	}}}
}
