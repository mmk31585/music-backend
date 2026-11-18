package middleware

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
)

// MaxBodySize enforces a global ingress body size limit by checking the
// Content-Length header before handlers run. Clients without Content-Length
// must still be bounded by handlers via http.MaxBytesReader.
func MaxBodySize(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		cl := c.Request.ContentLength
		if cl < 0 {
			// No Content-Length; downstream handlers should wrap with MaxBytesReader.
			c.Next()
			return
		}

		if cl > maxBytes {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{
				"success": false,
				"code":    "PAYLOAD_TOO_LARGE",
				"message": fmt.Sprintf("request body too large (limit %d bytes, got %d bytes)", maxBytes, cl),
			})
			return
		}

		c.Next()
	}
}
