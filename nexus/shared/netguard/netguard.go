// Package netguard validates outbound URLs configured from agent-supplied values.
//
// The admin console already lets a tenant administrator configure arbitrary connection URLs; agent-created
// connections are held to a stricter rule because the model is an untrusted input source:
//   - only http / https;
//   - no credentials embedded in the URL;
//   - no loopback / private / link-local / unspecified / multicast / CGNAT destinations. Both literal IPs
//     and resolved hostnames are checked.
package netguard

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// ValidateOutboundURL rejects URLs that could reach internal services or metadata endpoints.
func ValidateOutboundURL(ctx context.Context, raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("the URL must use http or https")
	}
	if u.Host == "" || u.Hostname() == "" {
		return fmt.Errorf("the URL must include a host")
	}
	if u.User != nil {
		return fmt.Errorf("the URL must not embed credentials (use auth_type=bearer and token_global_var instead)")
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if IsBlockedIP(ip) {
			return fmt.Errorf("the URL target %s is not a public address", ip.String())
		}
		return nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("cannot resolve host %q: %w", host, err)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("host %q resolved to no addresses", host)
	}
	for _, a := range addrs {
		if IsBlockedIP(a.IP) {
			return fmt.Errorf("the URL target %s resolves to a non-public address (%s)", host, a.IP.String())
		}
	}
	return nil
}

// IsBlockedIP reports whether an IP is in a range agent-created connections must never reach.
func IsBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		// 100.64.0.0/10 (carrier-grade NAT) and 0.0.0.0/8 are not covered by IsPrivate.
		if v4[0] == 100 && v4[1]&0xC0 == 64 {
			return true
		}
		if v4[0] == 0 {
			return true
		}
	}
	return false
}

// SanitizeURL returns scheme://host/path without userinfo, query or fragment, for list/audit output.
func SanitizeURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}
