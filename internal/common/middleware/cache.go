package middleware

import (
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
)

func CacheControl(maxAge time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if c.Request.Method != "GET" && c.Request.Method != "HEAD" {
			return
		}
		// Never cache responses at a shared CDN when caller sent credentials
		// or when a handler explicitly set Cache-Control (e.g. random tracks).
		if c.Writer.Header().Get("Cache-Control") != "" {
			return
		}
		if c.GetHeader("Authorization") != "" {
			return
		}
		if c.Writer.Status() >= 200 && c.Writer.Status() < 300 {
			secs := int(maxAge.Seconds())
			if secs <= 0 {
				return
			}
			val := fmt.Sprintf("public, max-age=%d, s-maxage=%d, stale-while-revalidate=%d", secs, secs*5, secs*10)
			c.Header("Cache-Control", val)
		}
	}
}

func NoCache() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store, no-cache, must-revalidate, proxy-revalidate")
		c.Header("Pragma", "no-cache")
		c.Header("Expires", "0")
		c.Next()
	}
}
