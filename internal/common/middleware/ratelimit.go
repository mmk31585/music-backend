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

// RateLimitIP applies a rate limit per client IP address.
func RateLimitIP(rdb *redis.Client, requests int, window time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if rdb == nil {
			c.Next()
			return
		}

		// Use c.FullPath() to prevent bypass via varying :id values in routes
		// that share the same route pattern (e.g., /api/v1/catalog/tracks/:id).
		key := fmt.Sprintf("ratelimit:ip:%s:%s:%s", c.ClientIP(), c.Request.Method, c.FullPath())
		count, err := rdb.Get(c.Request.Context(), key).Int()
		if err == redis.Nil {
			rdb.Set(c.Request.Context(), key, 1, window)
			c.Next()
			return
		}
		if err != nil {
			c.Next()
			return
		}

		if count >= requests {
			ttl, ttlErr := rdb.TTL(c.Request.Context(), key).Result()
			if ttlErr == nil {
				seconds := int(ttl.Seconds())
				if seconds < 0 {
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
			return
		}

		rdb.Incr(c.Request.Context(), key)
		c.Next()
	}
}

// RateLimitOptional applies a rate limit per user ID when available,
// falling back to IP address for unauthenticated callers. This is designed
// for routes using OptionalAuth to prevent abuse by anonymous users.
// Uses c.FullPath() for consistent routing-level limits.
func RateLimitOptional(rdb *redis.Client, requestsPerMinute int) gin.HandlerFunc {
	return func(c *gin.Context) {
		if rdb == nil {
			c.Next()
			return
		}

		// Key includes user ID when available, IP otherwise.
		// Route normalization via c.FullPath() ensures consistent rate limits.
		var key string
		userIDRaw, exists := c.Get("auth_user_id")
		if exists {
			userIDStr, ok := userIDRaw.(string)
			if ok && userIDStr != "" {
				key = fmt.Sprintf("ratelimit:user:%s:%s:%s", userIDStr, c.Request.Method, c.FullPath())
			} else {
				key = fmt.Sprintf("ratelimit:ip:%s:%s:%s", c.ClientIP(), c.Request.Method, c.FullPath())
			}
		} else {
			key = fmt.Sprintf("ratelimit:ip:%s:%s:%s", c.ClientIP(), c.Request.Method, c.FullPath())
		}

		count, err := rdb.Get(c.Request.Context(), key).Int()
		if err == redis.Nil {
			rdb.Set(c.Request.Context(), key, 1, time.Minute)
			c.Next()
			return
		}
		if err != nil {
			c.Next()
			return
		}

		if count >= requestsPerMinute {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"success": false,
				"code":    "RATE_LIMITED",
				"message": "too many requests, try again later",
			})
			return
		}

		rdb.Incr(c.Request.Context(), key)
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

		count, err := rdb.Get(c.Request.Context(), subjectKey).Int()
		if err == redis.Nil {
			rdb.Set(c.Request.Context(), subjectKey, 1, window)
			c.Next()
			return
		}
		if err != nil {
			c.Next()
			return
		}

		if count >= requests {
			ttl, ttlErr := rdb.TTL(c.Request.Context(), subjectKey).Result()
			if ttlErr == nil {
				seconds := int(ttl.Seconds())
				if seconds < 0 {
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
			return
		}

		rdb.Incr(c.Request.Context(), subjectKey)
		c.Next()
	}
}
