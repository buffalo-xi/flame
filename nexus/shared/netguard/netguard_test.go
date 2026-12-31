package netguard

import (
	"context"
	"net"
	"testing"
)

func TestIsBlockedIP(t *testing.T) {
	blocked := []string{"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "::1", "fc00::1", "fe80::1"}
	for _, raw := range blocked {
		if !IsBlockedIP(net.ParseIP(raw)) {
			t.Errorf("%s should be blocked", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"} {
		if IsBlockedIP(net.ParseIP(raw)) {
			t.Errorf("%s should be allowed", raw)
		}
	}
}

func TestValidateOutboundURL(t *testing.T) {
	ctx := context.Background()
	bad := []string{
		"ftp://example.com/x",
		"file:///etc/passwd",
		"http://",
		"http://user:pass@example.com/",
		"http://127.0.0.1:8080/mcp",
		"http://10.0.0.5/mcp",
		"http://169.254.169.254/latest/meta-data",
		"http://[::1]:8080/",
	}
	for _, raw := range bad {
		if err := ValidateOutboundURL(ctx, raw); err == nil {
			t.Errorf("ValidateOutboundURL(%q) should fail", raw)
		}
	}
	if err := ValidateOutboundURL(ctx, "https://8.8.8.8/v1"); err != nil {
		t.Errorf("public literal IP should pass: %v", err)
	}
}

func TestSanitizeURL(t *testing.T) {
	got := SanitizeURL("https://user:secret@example.com/mcp?token=abc#frag")
	if got != "https://example.com/mcp" {
		t.Fatalf("SanitizeURL = %q", got)
	}
}
