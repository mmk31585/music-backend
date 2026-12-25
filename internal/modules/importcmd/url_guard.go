package importcmd

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// ErrUnsafeImportURL is returned when an import URL uses a disallowed scheme
// or targets a loopback, private, link-local, or internal host (SSRF defense).
var ErrUnsafeImportURL = errors.New("import URL is not allowed")

// ValidateExternalURL ensures a URL intended for yt-dlp uses http/https and
// does not point at localhost, internal domains, or non-public IP addresses.
func ValidateExternalURL(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return fmt.Errorf("%w: empty URL", ErrUnsafeImportURL)
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("%w: malformed URL", ErrUnsafeImportURL)
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("%w: scheme %q not permitted", ErrUnsafeImportURL, parsed.Scheme)
	}

	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" {
		return fmt.Errorf("%w: missing host", ErrUnsafeImportURL)
	}

	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return fmt.Errorf("%w: host %q is blocked", ErrUnsafeImportURL, host)
	}

	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return fmt.Errorf("%w: IP %s is not public", ErrUnsafeImportURL, ip.String())
		}
	}

	return nil
}
