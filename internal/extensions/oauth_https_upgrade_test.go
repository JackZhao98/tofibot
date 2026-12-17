package extensions

import "testing"

// ERPNext behind a TLS proxy advertises http:// endpoints on its own https host; only those are upgraded (owner 2026-12-16).
func TestUpgradeSameHostHTTP(t *testing.T) {
	const base = "https://erp.example.com/api/v2/mcp"
	for raw, want := range map[string]string{
		"http://erp.example.com/api/method/frappe.integrations.oauth2.authorize?x=1": "https://erp.example.com/api/method/frappe.integrations.oauth2.authorize?x=1",
		"http://ERP.example.com:80/token":                                            "https://erp.example.com/token",
		"https://erp.example.com/token":                                              "https://erp.example.com/token",
		"http://auth.example.com/authorize":                                          "http://auth.example.com/authorize",
		"http://erp.example.com:8080/token":                                          "http://erp.example.com:8080/token",
		"":                                                                           "",
	} {
		if got := upgradeSameHostHTTP(raw, base); got != want {
			t.Errorf("%q: got %q, want %q", raw, got, want)
		}
	}
	if got := upgradeSameHostHTTP("http://erp.example.com/token", "http://erp.example.com/mcp"); got != "http://erp.example.com/token" {
		t.Errorf("an http endpoint must not be upgraded: %q", got)
	}
}
