package extensions

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"
)

// A service on the internet names its failure from the status or the error type (owner 2026-12-16).
func TestRemoteDiagnosticsNameTheCause(t *testing.T) {
	const url = "https://erp.example.com/api/v2/mcp"
	for want, err := range map[string]error{
		"remote_unauthorized":       &mcpHTTPStatusError{Status: 401, Err: errors.New("x")},
		"remote_forbidden":          &mcpHTTPStatusError{Status: 403, Err: errors.New("x")},
		"remote_not_found":          &mcpHTTPStatusError{Status: 404, Err: errors.New("x")},
		"remote_server_error":       &mcpHTTPStatusError{Status: 502, Err: errors.New("x")},
		"remote_host_not_found":     fmt.Errorf("dial: %w", &net.DNSError{Err: "no such host", Name: "erp.example.com", IsNotFound: true}),
		"remote_connection_refused": fmt.Errorf("dial: %w", syscall.ECONNREFUSED),
		"remote_tls":                fmt.Errorf("tls: %w", x509.UnknownAuthorityError{}),
		"remote_timeout":            fmt.Errorf("post: %w", context.DeadlineExceeded),
		"":                          errors.New("something else"),
	} {
		got := mcpInspectionDiagnostic("erp", url, err)
		if got.Code != want {
			t.Errorf("%v: code %q, want %q", err, got.Code, want)
		}
		if want == "" && got.Message != "MCP server connection or discovery failed" {
			t.Errorf("an unknown cause keeps the generic message, got %q", got.Message)
		}
	}
}
