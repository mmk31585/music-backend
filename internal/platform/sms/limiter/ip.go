package limiter

import (
	"net"
	"strings"
)

// ExtractIP returns the client IP to use for IP-based limiting.
//
// X-Forwarded-For is honored only when the remote address falls within one of
// the TrustedProxies CIDRs; otherwise the remote address is used as-is. When a
// trusted proxy is detected, the first X-Forwarded-For entry is taken as the
// client IP. This prevents untrusted clients from spoofing an internal IP by
// forging X-Forwarded-For.
func ExtractIP(remoteAddr, xff string, trusted []*net.IPNet) string {
	ip := remoteAddr
	if ip != "" {
		if host, _, err := net.SplitHostPort(ip); err == nil {
			ip = host
		}
	}
	if xff != "" && trusted != nil && isTrusted(ip, trusted) {
		parts := strings.Split(xff, ",")
		if len(parts) > 0 {
			if candidate := strings.TrimSpace(parts[0]); candidate != "" {
				ip = candidate
			}
		}
	}
	return ip
}

// isTrusted reports whether ip is contained in any of the trusted CIDRs.
func isTrusted(ip string, trusted []*net.IPNet) bool {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	for _, cidr := range trusted {
		if cidr.Contains(parsed) {
			return true
		}
	}
	return false
}
