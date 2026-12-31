// Package connections holds the validation rules shared by the admin handlers and the agent tools.
package connections

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"flame/nexus/shared/svcpath"
)

// ValidateName checks a connection identifier: non-empty ASCII letters and digits only.
func ValidateName(name string) error {
	if name == "" {
		return fmt.Errorf("the connection identifier (name) cannot be empty")
	}
	for _, r := range name {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return fmt.Errorf("the connection identifier (name) accepts ASCII letters and digits only, with no spaces or special characters")
		}
	}
	return nil
}

// RejectSelfLink stops an mcp/rpc connection from pointing at the tenant's own service endpoint
// (/service/<kind>/{schema}). An empty URL (stdio) is skipped.
func RejectSelfLink(schema, kind, rawURL string) error {
	if strings.TrimSpace(rawURL) == "" {
		return nil
	}
	if s := svcpath.SchemaFromURL(rawURL, kind); s != "" && s == schema {
		return fmt.Errorf("a connection cannot point at the tenant itself (%s)", s)
	}
	return nil
}

// Host is a small helper for tests and callers that only need the normalized host; returns "" on parse failure.
func Host(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return u.Hostname()
}

var headerTokenPattern = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")

// ValidateHeaderName checks an HTTP header name for use in an API-key auth configuration.
func ValidateHeaderName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("header_name cannot be empty")
	}
	if len(name) > 64 || !headerTokenPattern.MatchString(name) {
		return fmt.Errorf("header_name %q is not a valid HTTP header name", name)
	}
	switch strings.ToLower(name) {
	case "host", "content-length", "transfer-encoding", "connection", "upgrade":
		return fmt.Errorf("header_name %q is not allowed", name)
	}
	return nil
}
