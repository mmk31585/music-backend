// Package streaming provides a shared HTTP range-serving helper for media assets.
// It wraps http.ServeContent with a lazy io.ReadSeeker backed by Storage.GetObjectRange,
// so audio bytes are never fully buffered in memory.
package streaming

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/mmk31585/music-backend/internal/platform/storage"
)

// Source describes a media asset to be streamed.
type Source struct {
	// Storage is the storage backend used to fetch object bytes.
	Storage storage.Storage
	// Key is the storage object key.
	Key string
	// Info is the object metadata from storage.Stat.
	Info storage.ObjectInfo
	// MimeType is the stored DB MIME type, takes highest priority in content negotiation.
	MimeType string
}

// ServeOpts contains optional overrides for Serve.
type ServeOpts struct {
	// ContentType overrides the auto-detected content type.
	ContentType string
	// CacheControl overrides the default Cache-Control header.
	CacheControl string
	// Limiter caps concurrent streams (proxy mode only). May be nil.
	Limiter *Limiter
}

// countingResponseWriter wraps http.ResponseWriter to capture status code and bytes written.
type countingResponseWriter struct {
	http.ResponseWriter
	status  int
	written int64
	handled bool
}

func (c *countingResponseWriter) WriteHeader(code int) {
	c.status = code
	c.handled = true
	c.ResponseWriter.WriteHeader(code)
}

func (c *countingResponseWriter) Write(p []byte) (int, error) {
	if !c.handled {
		c.WriteHeader(http.StatusOK)
	}
	n, err := c.ResponseWriter.Write(p)
	c.written += int64(n)
	return n, err
}

// RangeReadSeeker is a lazy io.ReadSeeker backed by Storage.GetObjectRange.
// Seek only records the offset; Read opens a ranged storage read at the current offset.
// It honors the context for client-disconnect cancellation.
type RangeReadSeeker struct {
	storage storage.Storage
	key     string
	ctx     context.Context
	size    int64
	offset  int64
	reader  io.ReadCloser
}

// NewRangeReadSeeker creates a RangeReadSeeker backed by storage.
func NewRangeReadSeeker(storage storage.Storage, key string, size int64, ctx context.Context) *RangeReadSeeker {
	return &RangeReadSeeker{
		storage: storage,
		key:     key,
		ctx:     ctx,
		size:    size,
	}
}

// Seek records the offset and closes any open ranged reader.
// Seek(0, io.SeekEnd) returns the known size without reading to EOF.
func (r *RangeReadSeeker) Seek(offset int64, whence int) (int64, error) {
	if r.ctx.Err() != nil {
		return 0, r.ctx.Err()
	}

	if r.reader != nil {
		_ = r.reader.Close()
		r.reader = nil
	}

	switch whence {
	case io.SeekStart:
		r.offset = offset
	case io.SeekCurrent:
		if offset == 0 {
			return r.offset, nil
		}
		r.offset += offset
	case io.SeekEnd:
		r.offset = r.size + offset
	default:
		return 0, errors.New("invalid whence")
	}

	if r.offset < 0 {
		r.offset = 0
	}
	if r.offset > r.size {
		r.offset = r.size
	}

	return r.offset, nil
}

const (
	// ioCopyBufferSize matches io.Copy's default 32 KiB buffer used by http.ServeContent.
	ioCopyBufferSize = 32 * 1024
	// minStreamingChunkSize avoids issuing dozens of tiny 32 KiB S3 GetObjectRange
	// HTTP round-trips when streaming full covers or audio files.
	minStreamingChunkSize = 256 * 1024
)

// Read reads from a ranged storage read at the current offset.
func (r *RangeReadSeeker) Read(p []byte) (int, error) {
	if r.ctx.Err() != nil {
		return 0, r.ctx.Err()
	}

	if r.offset >= r.size {
		return 0, io.EOF
	}

	for {
		if r.reader == nil {
			remaining := r.size - r.offset
			want := int64(len(p))
			// Only widen reads for full streaming buffers (e.g. io.Copy's 32 KiB);
			// small explicit Range requests (like bytes=10-15) still fetch exact bytes.
			if want >= ioCopyBufferSize && want < minStreamingChunkSize {
				want = minStreamingChunkSize
			}
			if want > remaining {
				want = remaining
			}
			var err error
			r.reader, err = r.storage.GetObjectRange(r.ctx, r.key, r.offset, want)
			if err != nil {
				return 0, err
			}
		}

		n, err := r.reader.Read(p)
		r.offset += int64(n)

		if err == io.EOF {
			_ = r.reader.Close()
			r.reader = nil
			if r.offset < r.size {
				if n > 0 {
					return n, nil
				}
				continue
			}
		}

		return n, err
	}
}

// Close releases any open ranged reader.
func (r *RangeReadSeeker) Close() error {
	if r.reader != nil {
		err := r.reader.Close()
		r.reader = nil
		return err
	}
	return nil
}

// resolveContentType resolves the content type with priority:
// stored DB mime > Stat mime > extension > application/octet-stream.
func resolveContentType(source Source) string {
	if source.MimeType != "" {
		return source.MimeType
	}
	if source.Info.ContentType != "" {
		return source.Info.ContentType
	}
	if ct := mimeTypeByExtension(source.Key); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

// Serve streams a media asset using http.ServeContent with a lazy ranged reader.
// It sets Content-Type, Accept-Ranges, ETag, Last-Modified, X-Content-Type-Options,
// and a sane Cache-Control. Supports HEAD and conditional requests.
func Serve(w http.ResponseWriter, r *http.Request, source Source, opts ServeOpts) {
	ctx := r.Context()

	if opts.Limiter != nil {
		opts.Limiter.Acquire()
		defer opts.Limiter.Release()
	}

	seeker := NewRangeReadSeeker(source.Storage, source.Key, source.Info.Size, ctx)
	defer func() { _ = seeker.Close() }()

	contentType := opts.ContentType
	if contentType == "" {
		contentType = resolveContentType(source)
	}

	cw := &countingResponseWriter{ResponseWriter: w}
	w = cw

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	// ETag from object info.
	if source.Info.ETag != "" {
		w.Header().Set("ETag", source.Info.ETag)
	}

	// Handle If-None-Match (ETag) conditional request before ServeContent.
	if inm := r.Header.Get("If-None-Match"); inm != "" && source.Info.ETag != "" {
		if etagMatch(inm, source.Info.ETag) {
			w.WriteHeader(http.StatusNotModified)
			Metrics.bytesSent.Add(float64(cw.written))
			return
		}
	}

	// Default Cache-Control: no immutable unless the URL contains a content hash/UUID/ULID.
	cacheControl := opts.CacheControl
	if cacheControl == "" {
		cacheControl = "public, max-age=3600"
		if IsVersionedFilename(filepath.Base(source.Key)) {
			cacheControl = "public, max-age=31536000, immutable"
		}
	}
	w.Header().Set("Cache-Control", cacheControl)

	// Set Last-Modified if available.
	if !source.Info.ModTime.IsZero() {
		w.Header().Set("Last-Modified", source.Info.ModTime.UTC().Format(http.TimeFormat))
	}

	http.ServeContent(w, r, source.Key, source.Info.ModTime, seeker)

	// Record metrics after ServeContent completes.
	Metrics.bytesSent.Add(float64(cw.written))
	if cw.status == http.StatusPartialContent {
		Metrics.status206.Inc()
	} else {
		Metrics.status200.Inc()
	}
}

// etagMatch reports whether the client's If-None-Match value matches the resource ETag.
// Supports weak/strong comparison and the wildcard "*".
func etagMatch(inm, etag string) bool {
	if inm == "*" {
		return true
	}
	for _, v := range strings.Split(inm, ",") {
		v = strings.TrimSpace(v)
		if v == etag || strings.TrimPrefix(v, "W/") == strings.TrimPrefix(etag, "W/") {
			return true
		}
	}
	return false
}

// mimeTypeByExtension returns a MIME type based on file extension.
func mimeTypeByExtension(key string) string {
	switch strings.ToLower(filepath.Ext(key)) {
	case ".mp3":
		return "audio/mpeg"
	case ".ogg":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	case ".wav":
		return "audio/wav"
	case ".m4a", ".aac":
		return "audio/mp4"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	}
	return ""
}

// IsVersionedFilename reports whether a filename starts with a UUID or ULID token,
// making it safe to cache with "immutable".
func IsVersionedFilename(name string) bool {
	// UUID pattern: 8-4-4-4-12 hex
	parts := strings.Split(name, "-")
	if len(parts) == 5 {
		if len(parts[0]) == 8 && len(parts[1]) == 4 && len(parts[2]) == 4 && len(parts[3]) == 4 && len(parts[4]) >= 12 {
			return true
		}
	}
	// ULID pattern: 26-char Crockford Base32 prefix (e.g. "01MB0S3NRYRN571F8XR3THCXHX-cover.jpg")
	prefix := name
	if idx := strings.IndexByte(prefix, '-'); idx > 0 {
		prefix = prefix[:idx]
	} else if idx := strings.IndexByte(prefix, '.'); idx > 0 {
		prefix = prefix[:idx]
	}
	if len(prefix) == 26 && isCrockfordBase32(prefix) {
		return true
	}
	return false
}

func isCrockfordBase32(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		isDigit := c >= '0' && c <= '9'
		isUpper := c >= 'A' && c <= 'Z' && c != 'I' && c != 'L' && c != 'O' && c != 'U'
		if !isDigit && !isUpper {
			return false
		}
	}
	return true
}
