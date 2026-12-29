package app

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// RegisterMediaRoutes serves uploaded media. On Vercel the local filesystem is
// read-only, so when STORAGE_DRIVER=s3 the /uploads/* route reports a
// configuration error instead of crashing. Local disk serving remains for
// non-serverless deployments.
func RegisterMediaRoutes(r *gin.Engine, mediaRoot string) {
	// On serverless platforms with S3 storage, local disk is unavailable.
	// Report a clear configuration error instead of attempting local file I/O.
	if os.Getenv("VERCEL") == "1" && os.Getenv("STORAGE_DRIVER") == "s3" {
		r.Any("/uploads/*filepath", func(c *gin.Context) {
			c.Header("Content-Type", "application/json")
			c.Status(http.StatusServiceUnavailable)
			_, _ = c.Writer.Write([]byte(`{"success":false,"message":"media serving requires S3 storage on serverless; set STORAGE_DRIVER=s3 and configure S3_BUCKET/S3_ENDPOINT"}`))
		})
		return
	}

	corsHeaders := func(c *gin.Context) {
		c.Header("Cross-Origin-Resource-Policy", "cross-origin")
		origin := c.GetHeader("Origin")
		if origin != "" {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
			c.Header("Vary", "Origin")
		}
	}

	// GET: serve existing media file with range/ETag support.
	r.GET("/uploads/*filepath", func(c *gin.Context) {
		corsHeaders(c)
		serveGetMedia(c.Writer, c.Request, mediaRoot)
	})

	// PUT: direct upload proxy — stream request body to local storage.
	r.PUT("/uploads/*filepath", func(c *gin.Context) {
		corsHeaders(c)
		servePutUpload(c.Writer, c.Request, mediaRoot)
	})

	// OPTIONS: CORS preflight for media endpoints.
	r.OPTIONS("/uploads/*filepath", func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if origin != "" {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
			c.Header("Access-Control-Allow-Methods", "GET,PUT,OPTIONS")
			c.Header("Access-Control-Allow-Headers", "Origin, Content-Type, Accept, Authorization, X-Request-ID")
			c.Header("Access-Control-Max-Age", "600")
			c.Header("Vary", "Origin")
		}
		c.Status(http.StatusNoContent)
	})
}

// serveGetMedia handles GET /uploads/*filepath — serves an existing file with
// ETag, range, and cache headers.
func serveGetMedia(w http.ResponseWriter, req *http.Request, mediaRoot string) {
	// Set CORS headers for cross-origin access (e.g., frontend on different port fetching cover images).
	origin := req.Header.Get("Origin")
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Vary", "Origin")
	}

	requestedPath := req.URL.Path[len("/uploads/"):]

	if requestedPath == "" {
		http.Error(w, `{"success":false,"message":"file not found"}`, http.StatusNotFound)
		return
	}

	cleanPath := filepath.Clean(requestedPath)
	if strings.HasPrefix(cleanPath, "..") {
		http.Error(w, `{"success":false,"message":"forbidden"}`, http.StatusForbidden)
		return
	}

	fullPath := filepath.Join(mediaRoot, cleanPath)

	file, err := os.Open(fullPath)
	if err != nil {
		http.Error(w, `{"success":false,"message":"file not found"}`, http.StatusNotFound)
		return
	}
	defer func() { _ = file.Close() }()

	stat, err := file.Stat()
	if err != nil || stat.IsDir() {
		http.Error(w, `{"success":false,"message":"file not found"}`, http.StatusNotFound)
		return
	}

	// Compute ETag from file info
	etag := computeETag(fullPath, stat)
	w.Header().Set("ETag", etag)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")

	// Support If-None-Match
	if match := req.Header.Get("If-None-Match"); match != "" {
		if match == etag || match == `"`+etag+`"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}

	// Support If-Modified-Since
	if modSince := req.Header.Get("If-Modified-Since"); modSince != "" {
		if t, err := time.Parse(http.TimeFormat, modSince); err == nil {
			if !stat.ModTime().After(t) {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
	}

	// Serve with full range support
	http.ServeContent(w, req, stat.Name(), stat.ModTime(), file)
}

// servePutUpload handles PUT /uploads/*filepath — streams the request body to
// local storage under mediaRoot, creating parent directories as needed.
func servePutUpload(w http.ResponseWriter, req *http.Request, mediaRoot string) {
	requestedPath := req.URL.Path[len("/uploads/"):]

	if requestedPath == "" {
		http.Error(w, `{"success":false,"message":"invalid path"}`, http.StatusBadRequest)
		return
	}

	cleanPath := filepath.Clean(requestedPath)
	if strings.HasPrefix(cleanPath, "..") {
		http.Error(w, `{"success":false,"message":"forbidden"}`, http.StatusForbidden)
		return
	}

	fullPath := filepath.Join(mediaRoot, cleanPath)

	// Create parent directories (e.g. ingestion-audio/, track-covers/).
	if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
		http.Error(w, `{"success":false,"message":"failed to create directory"}`, http.StatusInternalServerError)
		return
	}

	// Create/truncate the file and stream the request body into it.
	file, err := os.Create(fullPath)
	if err != nil {
		http.Error(w, `{"success":false,"message":"failed to create file"}`, http.StatusInternalServerError)
		return
	}
	defer func() { _ = file.Close() }()

	written, err := io.Copy(file, req.Body)
	if err != nil {
		http.Error(w, `{"success":false,"message":"failed to write file"}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
	w.WriteHeader(http.StatusOK)
	buf := make([]byte, 0, 256)
	buf = fmt.Appendf(buf, `{"success":true,"message":"uploaded","bytes":%d}`, written)
	_, _ = w.Write(buf)
}

func computeETag(path string, stat os.FileInfo) string {
	h := sha256.New()
	h.Write([]byte(path))
	h.Write([]byte(strconv.FormatInt(stat.Size(), 10)))
	h.Write([]byte(stat.ModTime().UTC().Format(time.RFC3339)))
	return fmt.Sprintf(`"%s"`, hex.EncodeToString(h.Sum(nil)))
}
