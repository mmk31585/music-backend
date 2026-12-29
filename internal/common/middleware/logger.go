package middleware

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// GinZapLogger returns a Gin middleware that logs HTTP requests using Zap.
// It includes request ID, status, latency, and skips logging for specified paths.
func GinZapLogger(log *zap.Logger, skipPaths ...string) gin.HandlerFunc {
	skipMap := make(map[string]bool, len(skipPaths))
	for _, p := range skipPaths {
		skipMap[p] = true
	}

	return func(c *gin.Context) {
		// Skip logging for specified paths (e.g., health checks)
		if skipMap[c.Request.URL.Path] {
			c.Next()
			return
		}

		start := time.Now()
		path := c.Request.URL.Path
		rawQuery := c.Request.URL.RawQuery
		requestID := getRequestID(c)

		c.Next()

		latency := time.Since(start)

		if rawQuery != "" {
			path = path + "?" + redactQueryString(rawQuery)
		}

		fields := []zap.Field{
			zap.String("request_id", requestID),
			zap.Int("status", c.Writer.Status()),
			zap.String("method", c.Request.Method),
			zap.String("path", path),
			zap.String("ip", c.ClientIP()),
			zap.String("user_agent", c.Request.UserAgent()),
			zap.String("referer", c.Request.Referer()),
			zap.Duration("latency", latency),
			zap.Int("body_size", c.Writer.Size()),
		}

		// Add user ID if authenticated (you can extend this)
		if userID, exists := c.Get("auth_user_id"); exists {
			fields = append(fields, zap.Any("user_id", userID))
		}

		// Add any request errors
		if len(c.Errors) > 0 {
			fields = append(fields, zap.String("errors", c.Errors.String()))
		}

		status := c.Writer.Status()
		switch {
		case status >= 500:
			log.Error("http request", fields...)
		case status >= 400:
			log.Warn("http request", fields...)
		default:
			log.Info("http request", fields...)
		}
	}
}

// GinZapRecovery recovers from panics, logs them with stack trace, and returns 500.
func GinZapRecovery(log *zap.Logger, skipPaths ...string) gin.HandlerFunc {
	skipMap := make(map[string]bool, len(skipPaths))
	for _, p := range skipPaths {
		skipMap[p] = true
	}

	return func(c *gin.Context) {
		if skipMap[c.Request.URL.Path] {
			defer func() {
				if err := recover(); err != nil {
					// Log with stack trace even for skipped paths? Probably yes.
					log.Error("panic recovered",
						zap.Any("error", err),
						zap.String("method", c.Request.Method),
						zap.String("path", c.Request.URL.Path),
						zap.String("ip", c.ClientIP()),
						zap.Stack("stack"),
					)
					c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
						"success": false,
						"message": "internal server error",
					})
				}
			}()
			c.Next()
			return
		}

		defer func() {
			if err := recover(); err != nil {
				log.Error("panic recovered",
					zap.Any("error", err),
					zap.String("method", c.Request.Method),
					zap.String("path", c.Request.URL.Path),
					zap.String("ip", c.ClientIP()),
					zap.Stack("stack"), // full stack trace
				)
				c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"message": "internal server error",
				})
			}
		}()
		c.Next()
	}
}

func getRequestID(c *gin.Context) string {
	if id, exists := c.Get(string(RequestIDKey)); exists {
		if str, ok := id.(string); ok {
			return str
		}
	}
	return ""
}

// redactQueryString masks sensitive query parameter values (such as JWT tokens)
// so credentials are never written to HTTP access logs.
func redactQueryString(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}

	parts := strings.Split(rawQuery, "&")
	redacted := false
	for i, part := range parts {
		eq := strings.IndexByte(part, '=')
		if eq <= 0 {
			continue
		}
		key := part[:eq]
		if decoded, err := url.QueryUnescape(key); err == nil {
			key = decoded
		}
		if isSensitiveQueryParam(key) {
			parts[i] = part[:eq+1] + "[REDACTED]"
			redacted = true
		}
	}
	if !redacted {
		return rawQuery
	}
	return strings.Join(parts, "&")
}

func isSensitiveQueryParam(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "token", "access_token", "refresh_token":
		return true
	default:
		return false
	}
}
