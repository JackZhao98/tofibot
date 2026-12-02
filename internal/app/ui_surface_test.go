package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestUISurfaceAcceptsEveryCatalogComponent(t *testing.T) {
	spec := `{"title":"Synthetic","components":[
	{"type":"table","columns":[{"label":"Name"},{"label":"Qty","align":"end"}],"rows":[["a",1],["b",2.5]]},
	{"type":"key_value","items":[{"label":"k","value":"v"}]},
	{"type":"choice","id":"c1","mode":"multi","options":[{"id":"x","label":"X"},{"id":"y","label":"Y","description":"d"}]},
	{"type":"chart","kind":"line","series":[{"name":"s","points":[{"x":"1","y":2},{"x":"2","y":3}]}]},
	{"type":"checklist","items":[{"label":"one","state":"done"},{"label":"two","state":"active"}]},
	{"type":"comparison","options":[{"name":"A","recommended":true},{"name":"B"}],"rows":[{"label":"r","values":["1",2]}]}]}`
	canon, text, err := normalizeUISurface(json.RawMessage(spec))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(canon) || !strings.Contains(text, "choice c1") || !strings.Contains(text, "b | 2.5") {
		t.Fatalf("canon=%s text=%q", canon, text)
	}
}

func TestUISurfaceRejectsWhatTheCatalogDoesNotOwn(t *testing.T) {
	cases := map[string]string{
		"unknown type":     `{"components":[{"type":"html","body":"<b>x</b>"}]}`,
		"unknown property": `{"components":[{"type":"key_value","items":[{"label":"a","value":"b","href":"x"}]}]}`,
		"ragged row":       `{"components":[{"type":"table","columns":[{"label":"a"}],"rows":[["1","2"]]}]}`,
		"object cell":      `{"components":[{"type":"table","columns":[{"label":"a"}],"rows":[[{"x":1}]]}]}`,
		"one option":       `{"components":[{"type":"choice","id":"c","mode":"single","options":[{"id":"a","label":"A"}]}]}`,
		"duplicate choice": `{"components":[{"type":"choice","id":"c","mode":"single","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}]},{"type":"choice","id":"c","mode":"single","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}]}]}`,
		"bad state":        `{"components":[{"type":"checklist","items":[{"label":"a","state":"x"}]}]}`,
		"empty":            `{"components":[]}`,
	}
	for name, spec := range cases {
		if _, _, err := normalizeUISurface(json.RawMessage(spec)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestShowUIDescriptionHasNoExampleSentences(t *testing.T) {
	d := strings.ToLower(showUIDescription)
	for _, banned := range []string{"e.g.", "for example", "such as", "i.e."} {
		if strings.Contains(d, banned) {
			t.Errorf("description contains %q", banned)
		}
	}
	if len(showUIDescription) > 1024 {
		t.Errorf("description is %d bytes, limit 1024", len(showUIDescription))
	}
}
