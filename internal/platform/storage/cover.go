package storage

import (
	"context"
	"net/url"
	"strings"
)

var knownCoverPrefixes = []string{
	"catalog-external-images/",
	"catalog-covers/",
	"track-covers/",
	"album-covers/",
	"artist-images/",
	"avatars/",
	"user-avatars/",
	"profile-images/",
}

// IsPresignedURL reports whether raw looks like a time-limited S3 presigned URL
// that will expire (contains X-Amz-Expires or X-Amz-Signature).
func IsPresignedURL(raw string) bool {
	if raw == "" {
		return false
	}
	lower := strings.ToLower(raw)
	return strings.Contains(lower, "x-amz-expires=") || strings.Contains(lower, "x-amz-signature=")
}

// ExtractCoverObjectKey extracts a stable storage object key from a raw key or URL
// (stripping scheme, host, optional bucket prefix, and query string).
// Returns "" if raw is empty or does not match a known storage key prefix.
func ExtractCoverObjectKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}

	// Strip query string and fragment before inspecting path.
	if q := strings.IndexByte(s, '?'); q != -1 {
		s = s[:q]
	}
	if h := strings.IndexByte(s, '#'); h != -1 {
		s = s[:h]
	}

	if parsed, err := url.Parse(s); err == nil && parsed.Path != "" {
		s = parsed.Path
	}

	s = strings.TrimLeft(s, "/")
	if s == "" {
		return ""
	}

	for _, prefix := range knownCoverPrefixes {
		if strings.HasPrefix(s, prefix) {
			return s
		}
		if idx := strings.Index(s, "/"+prefix); idx != -1 {
			return s[idx+1:]
		}
	}

	return ""
}

// ResolveCoverURL resolves a stored cover_key (or legacy presigned cover_url)
// through storage.GetURL at read time so clients always receive a fresh URL.
// Falls back to fallbackURL only when it is a non-expiring URL.
func ResolveCoverURL(ctx context.Context, st Storage, key, fallbackURL string) string {
	trimmedKey := strings.TrimSpace(key)
	if trimmedKey != "" && st != nil {
		if freshURL, err := st.GetURL(ctx, trimmedKey); err == nil && freshURL != "" {
			return freshURL
		}
	}

	fb := strings.TrimSpace(fallbackURL)
	if fb == "" {
		return ""
	}

	// Legacy rows may still contain an expiring presigned URL in cover_url.
	// Extract its object key and re-sign instead of returning a dead 403 URL.
	if IsPresignedURL(fb) {
		if extracted := ExtractCoverObjectKey(fb); extracted != "" && st != nil {
			if freshURL, err := st.GetURL(ctx, extracted); err == nil && freshURL != "" {
				return freshURL
			}
		}
		return ""
	}

	// If fallbackURL is a raw storage key, sign it.
	if !strings.HasPrefix(fb, "http://") && !strings.HasPrefix(fb, "https://") && !strings.HasPrefix(fb, "/") {
		if extracted := ExtractCoverObjectKey(fb); extracted != "" && st != nil {
			if freshURL, err := st.GetURL(ctx, extracted); err == nil && freshURL != "" {
				return freshURL
			}
		}
	}

	return fb
}

// ResolveCoverURLPtr is a pointer-safe wrapper around ResolveCoverURL.
func ResolveCoverURLPtr(ctx context.Context, st Storage, key, fallbackURL *string) *string {
	var k, fb string
	if key != nil {
		k = *key
	}
	if fallbackURL != nil {
		fb = *fallbackURL
	}
	resolved := ResolveCoverURL(ctx, st, k, fb)
	if resolved == "" {
		return nil
	}
	return &resolved
}
