package middleware

import (
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

// ErrBodyTooLarge is returned when the request body exceeds the configured limit.
var ErrBodyTooLarge = errors.New("request body too large")

// BodyLimit returns a Gin middleware that rejects requests whose body exceeds
// maxBytes. It checks Content-Length when available and wraps the request body
// reader to catch chunked or missing Content-Length uploads.
func BodyLimit(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.ContentLength > maxBytes {
			c.AbortWithStatus(http.StatusRequestEntityTooLarge)
			return
		}

		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		c.Next()
	}
}

// safeRead reads at most maxBytes from r, returning ErrBodyTooLarge if more data exists.
func safeRead(r io.Reader, maxBytes int64) ([]byte, error) {
	buf := make([]byte, maxBytes+1)
	n, err := io.ReadFull(r, buf)
	if err == io.ErrUnexpectedEOF {
		return buf[:n], nil
	}
	if err != nil && err != io.EOF {
		return nil, err
	}
	if n == int(maxBytes+1) {
		return nil, ErrBodyTooLarge
	}
	return buf[:n], nil
}
