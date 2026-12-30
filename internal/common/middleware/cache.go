package middleware

import (
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
)

func CacheControl(maxAge time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		secs := int(maxAge.Seconds())
		// Set Cache-Control BEFORE c.Next() so Go net/http includes it before
		// the handler flushes headers via c.JSON(...). Never cache credentialed
		// or non-GET/HEAD requests at a shared CDN.
		if secs > 0 &&
			(c.Request.Method == "GET" || c.Request.Method == "HEAD") &&
			c.GetHeader("Authorization") == "" &&
			c.Writer.Header().Get("Cache-Control") == "" {
			val := fmt.Sprintf("public, max-age=%d, s-maxage=%d, stale-while-revalidate=%d", secs, secs*5, secs*10)
			c.Header("Cache-Control", val)
		}
		c.Next()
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
