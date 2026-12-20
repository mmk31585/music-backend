package auth

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSanitizeMetadata_AllowlistDropsPIIAndSecrets(t *testing.T) {
	t.Parallel()

	input := map[string]any{
		"reason":         "abuse",
		"ip":             "203.0.113.10",
		"user_agent":     "MuseClient/1.0",
		"phone_masked":   "*********6789",
		"session_id":     "sess-1",
		"new_role":       UserRoleModerator,
		"old_role":       UserRoleListener,
		"phone":          "+989123456789", // PII — must be stripped
		"code":           "123456",        // OTP secret — must be stripped
		"password":       "s3cr3t",        // secret — must be stripped
		"refresh_token":  "rt-secret",     // secret — must be stripped
		"access_token":   "at-secret",     // secret — must be stripped
		"custom_unknown": "drop-me",
	}

	got := SanitizeMetadata(input)
	require.NotNil(t, got)
	assert.Equal(t, "abuse", got["reason"])
	assert.Equal(t, "203.0.113.10", got["ip"])
	assert.Equal(t, "MuseClient/1.0", got["user_agent"])
	assert.Equal(t, "*********6789", got["phone_masked"])
	assert.Equal(t, "sess-1", got["session_id"])
	assert.Equal(t, UserRoleModerator, got["new_role"])
	assert.Equal(t, UserRoleListener, got["old_role"])

	for _, forbidden := range []string{"phone", "code", "password", "refresh_token", "access_token", "custom_unknown"} {
		_, exists := got[forbidden]
		assert.False(t, exists, "forbidden key %q must be stripped", forbidden)
	}

	// Nil / empty / all-disallowed inputs return nil.
	assert.Nil(t, SanitizeMetadata(nil))
	assert.Nil(t, SanitizeMetadata(map[string]any{}))
	assert.Nil(t, SanitizeMetadata(map[string]any{"phone": "+989123456789", "code": "654321"}))
}

func TestMaskPhone(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want string
	}{
		{in: "+989123456789", want: "*********6789"},
		{in: "0912", want: "0912"},
		{in: "123", want: "****"},
		{in: "", want: "****"},
	}

	for _, tt := range tests {
		assert.Equal(t, tt.want, MaskPhone(tt.in))
	}
}

func TestExtractAuditColumns(t *testing.T) {
	t.Parallel()

	ip, ua := extractAuditColumns(map[string]any{
		"ip":         " 203.0.113.42 ",
		"user_agent": " Mozilla/5.0 ",
	})
	assert.Equal(t, "203.0.113.42", ip)
	assert.Equal(t, "Mozilla/5.0", ua)

	// Truncates overly long IP to fit VARCHAR(45).
	longIP := strings.Repeat("a", 60)
	ip2, ua2 := extractAuditColumns(map[string]any{"ip": longIP, "user_agent": "   "})
	assert.Equal(t, strings.Repeat("a", 45), ip2)
	assert.Nil(t, ua2)

	// Nil / missing returns (nil, nil).
	ip3, ua3 := extractAuditColumns(nil)
	assert.Nil(t, ip3)
	assert.Nil(t, ua3)
}
