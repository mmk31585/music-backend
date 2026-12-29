package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestRedactQueryString(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "empty query",
			input: "",
			want:  "",
		},
		{
			name:  "no sensitive params preserves order and encoding",
			input: "limit=20&q=%D8%B4%D8%AC%D8%B1%DB%8C%D8%A7%D9%86&offset=0",
			want:  "limit=20&q=%D8%B4%D8%AC%D8%B1%DB%8C%D8%A7%D9%86&offset=0",
		},
		{
			name:  "redacts single token",
			input: "token=eyJhbGciOiJIUzI1NiJ9.payload.sig",
			want:  "token=[REDACTED]",
		},
		{
			name:  "redacts token alongside other params",
			input: "foo=1&token=secret-jwt&bar=2",
			want:  "foo=1&token=[REDACTED]&bar=2",
		},
		{
			name:  "redacts multiple tokens and variants case-insensitively",
			input: "Token=one&access_token=two&refresh_token=three&token=four",
			want:  "Token=[REDACTED]&access_token=[REDACTED]&refresh_token=[REDACTED]&token=[REDACTED]",
		},
		{
			name:  "redacts percent-encoded token key",
			input: "%74oken=encoded-secret&ok=1",
			want:  "%74oken=[REDACTED]&ok=1",
		},
		{
			name:  "handles bare flag without equals",
			input: "debug&token=secret",
			want:  "debug&token=[REDACTED]",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, redactQueryString(tc.input))
		})
	}
}

func TestGinZapLogger_RedactsTokenQueryParam(t *testing.T) {
	gin.SetMode(gin.TestMode)

	core, logs := observer.New(zap.InfoLevel)
	logger := zap.New(core)

	r := gin.New()
	r.Use(GinZapLogger(logger))
	r.GET("/api/v1/player/tracks/:id/stream", func(c *gin.Context) {
		c.Status(http.StatusFound)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/player/tracks/abc/stream?token=super-secret-jwt&foo=bar", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusFound, w.Code)
	entries := logs.All()
	require.Len(t, entries, 1)
	pathVal, ok := entries[0].ContextMap()["path"].(string)
	require.True(t, ok)
	assert.Equal(t, "/api/v1/player/tracks/abc/stream?token=[REDACTED]&foo=bar", pathVal)
	assert.NotContains(t, pathVal, "super-secret-jwt")
}
