package extensions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The agentic-client requirement and the Personal mode quick setup are
// guidance in every UI language: the setup steps and hints must exist, name
// the console checkbox, and no longer send people to Developer Preview
// enrolment (the Workspace MCP servers are generally available).
func TestGoogleAgenticGuidanceExistsInEveryLocale(t *testing.T) {
	for _, locale := range []string{"en", "zh-CN", "zh-TW", "ja", "ko", "de", "fr"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "ui", "src", "locales", locale, "extensions.json"))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Catalog struct {
				GoogleSetup map[string]string `json:"google_setup"`
			} `json:"catalog"`
			Google map[string]any `json:"google"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		for name, text := range map[string]string{"catalog.google_setup.agentic_client": doc.Catalog.GoogleSetup["agentic_client"], "google.agentic_hint": str(doc.Google["agentic_hint"])} {
			if !strings.Contains(text, "AI-powered agent") {
				t.Errorf("%s %s: %q", locale, name, text)
			}
		}
		for name, text := range map[string]string{"catalog.google_setup.personal_mode": doc.Catalog.GoogleSetup["personal_mode"], "google.personal_hint": str(doc.Google["personal_hint"])} {
			if !strings.Contains(text, "Personal mode") || strings.Contains(text, "Developer Preview Program") {
				t.Errorf("%s %s: %q", locale, name, text)
			}
		}
	}
}

// str reads a string leaf from a locale section that also holds nested groups.
func str(v any) string {
	s, _ := v.(string)
	return s
}
