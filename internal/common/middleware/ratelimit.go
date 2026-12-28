package middleware

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

const maxRateLimitBodyBytes = 64 * 1024 // 64 KiB cap for JSON body inspection

// atomicIncrScript atomically increments a rate-limit counter, sets its TTL on
// first hit, and returns {current_count, pttl_ms}.
// Using a single Lua script eliminates the GET/SET/INCR TOCTOU race and
// reduces Redis round-trips from 3 to 1.
var atomicIncrScript = redis.NewScript(`
local current = redis.call('INCR', KEYS[1])
if current == 1 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
local pttl = redis.call('PTTL', KEYS[1])
return {current, pttl}
`)

func checkAtomicRateLimit(c *gin.Context, rdb *redis.Client, key string, limit int, window time.Duration, setRetryAfter bool) bool {
	res, err := atomicIncrScript.Run(c.Request.Context(), rdb, []string{key}, window.Milliseconds()).Int64Slice()
	if err != nil || len(res) < 2 {
		// On unexpected Redis error, allow request to avoid taking down API.
		return true
	}

	count := int(res[0])
	pttlMs := res[1]

	if count > limit {
		if setRetryAfter {
			seconds := int((pttlMs + 999) / 1000)
			if seconds <= 0 {
				seconds = int(window.Seconds())
			}
			if seconds > 0 {
				c.Header("Retry-After", strconv.Itoa(seconds))
			}
		}
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
			"success": false,
			"code":    "RATE_LIMITED",
			"message": "too many requests, try again later",
		})
		return false
	}

	return true
}

// resolveRateLimitIP extracts the real client IP on Vercel serverless where
// Gin's c.ClientIP() often sees 127.0.0.1.
func resolveRateLimitIP(c *gin.Context) string {
	ip := c.ClientIP()
	if ip != "127.0.0.1" && ip != "::1" && ip != "" {
		return ip
	}
	for _, header := range []string{"X-Vercel-Forwarded-For", "X-Real-Ip", "X-Forwarded-For"} {
		if raw := strings.TrimSpace(c.GetHeader(header)); raw != "" {
			if idx := strings.IndexByte(raw, ','); idx > 0 {
				raw = strings.TrimSpace(raw[:idx])
			}
			if raw != "" {
				return raw
			}
		}
	}
	return ip
}

// RateLimitIP applies an atomic rate limit per client IP address.
func RateLimitIP(rdb *redis.Client, requests int, window time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if rdb == nil {
			c.Next()
			return
		}

		// Use c.FullPath() to prevent bypass via varying :id values in routes
		// that share the same route pattern (e.g., /api/v1/catalog/tracks/:id).
		key := fmt.Sprintf("ratelimit:ip:%s:%s:%s", resolveRateLimitIP(c), c.Request.Method, c.FullPath())
		if !checkAtomicRateLimit(c, rdb, key, requests, window, true) {
			return
		}
		c.Next()
	}
}

// RateLimitOptional applies an atomic rate limit per user ID when available,
// falling back to IP address for unauthenticated callers. This is designed
// for routes using OptionalAuth to prevent abuse by anonymous users.
// Uses c.FullPath() for consistent routing-level limits.
func RateLimitOptional(rdb *redis.Client, requestsPerMinute int) gin.HandlerFunc {
	return func(c *gin.Context) {
		if rdb == nil {
			c.Next()
			return
		}

		var key string
		userIDRaw, exists := c.Get("auth_user_id")
		if exists {
			userIDStr, ok := userIDRaw.(string)
			if ok && userIDStr != "" {
				key = fmt.Sprintf("ratelimit:user:%s:%s:%s", userIDStr, c.Request.Method, c.FullPath())
			} else {
				key = fmt.Sprintf("ratelimit:ip:%s:%s:%s", resolveRateLimitIP(c), c.Request.Method, c.FullPath())
			}
		} else {
			key = fmt.Sprintf("ratelimit:ip:%s:%s:%s", resolveRateLimitIP(c), c.Request.Method, c.FullPath())
		}

		if !checkAtomicRateLimit(c, rdb, key, requestsPerMinute, time.Minute, true) {
			return
		}
		c.Next()
	}
}

// RateLimitPhone inspects a bounded prefix of the JSON body (up to 64 KiB) and
// rate-limits by hashed refreshToken, phone, or email so routes like
// /auth/refresh cannot be abused or OOM'd by oversized request bodies.
func RateLimitPhone(rdb *redis.Client, requests int, window time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if rdb == nil || c.Request.Body == nil {
			c.Next()
			return
		}

		origBody := c.Request.Body
		data, err := io.ReadAll(io.LimitReader(origBody, maxRateLimitBodyBytes+1))
		if err != nil {
			c.Request.Body = struct {
				io.Reader
				io.Closer
			}{
				Reader: io.MultiReader(bytes.NewReader(data), origBody),
				Closer: origBody,
			}
			c.Next()
			return
		}

		// Restore body for downstream handlers without losing unread bytes if oversized.
		if len(data) > maxRateLimitBodyBytes {
			c.Request.Body = struct {
				io.Reader
				io.Closer
			}{
				Reader: io.MultiReader(bytes.NewReader(data), origBody),
				Closer: origBody,
			}
			c.Next()
			return
		}
		_ = origBody.Close()
		c.Request.Body = io.NopCloser(bytes.NewReader(data))

		var body struct {
			RefreshToken string `json:"refreshToken"`
			Phone        string `json:"phone"`
			Email        string `json:"email"`
		}
		if err := json.Unmarshal(data, &body); err != nil {
			c.Next()
			return
		}

		var subjectKey string
		switch {
		case strings.TrimSpace(body.RefreshToken) != "":
			sum := sha256.Sum256([]byte(strings.TrimSpace(body.RefreshToken)))
			subjectKey = fmt.Sprintf("ratelimit:token:%s:%s:%s", hex.EncodeToString(sum[:16]), c.Request.Method, c.FullPath())
		case strings.TrimSpace(body.Phone) != "":
			subjectKey = fmt.Sprintf("ratelimit:phone:%s:%s:%s", strings.TrimSpace(body.Phone), c.Request.Method, c.FullPath())
		case strings.TrimSpace(body.Email) != "":
			subjectKey = fmt.Sprintf("ratelimit:email:%s:%s:%s", strings.ToLower(strings.TrimSpace(body.Email)), c.Request.Method, c.FullPath())
		default:
			c.Next()
			return
		}

		if !checkAtomicRateLimit(c, rdb, subjectKey, requests, window, true) {
			return
		}
		c.Next()
	}
}
