package streaming

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mmk31585/music-backend/internal/platform/storage"
)

// mockStorage records GetObjectRange calls and returns a fixed byte slice.
type mockStorage struct {
	ranges    []storageGetRangeCall
	objData   map[string][]byte
	objInfo   map[string]storage.ObjectInfo
	returnErr error
	statErr   error
}

type storageGetRangeCall struct {
	Key    string
	Start  int64
	Length int64
	Ctx    context.Context
}

func (m *mockStorage) Upload(ctx context.Context, key string, reader io.Reader, size int64, contentType string) error {
	return nil
}
func (m *mockStorage) Get(ctx context.Context, key string) ([]byte, error) {
	return nil, nil
}
func (m *mockStorage) GetObject(ctx context.Context, key string) (io.ReadCloser, error) {
	return nil, nil
}
func (m *mockStorage) GetObjectRange(ctx context.Context, key string, start, length int64) (io.ReadCloser, error) {
	m.ranges = append(m.ranges, storageGetRangeCall{Key: key, Start: start, Length: length, Ctx: ctx})
	if m.returnErr != nil {
		return nil, m.returnErr
	}
	data, ok := m.objData[key]
	if !ok {
		return nil, storage.ErrNotFound
	}
	if start >= int64(len(data)) {
		return io.NopCloser(strings.NewReader("")), nil
	}
	end := start + length
	if end > int64(len(data)) {
		end = int64(len(data))
	}
	if length <= 0 {
		end = int64(len(data))
	}
	return io.NopCloser(strings.NewReader(string(data[start:end]))), nil
}
func (m *mockStorage) Delete(ctx context.Context, key string) error { return nil }
func (m *mockStorage) Exists(ctx context.Context, key string) (bool, error) {
	_, ok := m.objData[key]
	return ok, nil
}
func (m *mockStorage) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	if m.statErr != nil {
		return storage.ObjectInfo{}, m.statErr
	}
	info, ok := m.objInfo[key]
	if !ok {
		return storage.ObjectInfo{}, storage.ErrNotFound
	}
	return info, nil
}
func (m *mockStorage) GetURL(ctx context.Context, key string) (string, error) { return "", nil }
func (m *mockStorage) Copy(ctx context.Context, srcKey, dstKey string) error  { return nil }
func (m *mockStorage) PresignPut(ctx context.Context, key string, contentType string, ttl time.Duration) (string, error) {
	return "", nil
}

func TestServe_NoRange_ReturnsFullContent(t *testing.T) {
	m := &mockStorage{
		objData: map[string][]byte{"track-audio/abc.mp3": []byte("0123456789")},
		objInfo: map[string]storage.ObjectInfo{
			"track-audio/abc.mp3": {Size: 10, ETag: `"abc123"`, ContentType: "audio/mpeg", ModTime: time.Now()},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/stream/track-audio/abc.mp3", nil)
	req = req.WithContext(context.Background())
	w := httptest.NewRecorder()

	source := Source{Storage: m, Key: "track-audio/abc.mp3", Info: m.objInfo["track-audio/abc.mp3"], MimeType: "audio/mpeg"}
	Serve(w, req, source, ServeOpts{})

	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "audio/mpeg", w.Header().Get("Content-Type"))
	require.Equal(t, "bytes", w.Header().Get("Accept-Ranges"))
	require.Equal(t, `"abc123"`, w.Header().Get("ETag"))
	require.Equal(t, "10", w.Header().Get("Content-Length"))
	require.Equal(t, "0123456789", w.Body.String())
	require.Len(t, m.ranges, 1)
	require.Equal(t, int64(0), m.ranges[0].Start)
}

func TestServe_Range_OutOfBounds_Returns416(t *testing.T) {
	m := &mockStorage{
		objData: map[string][]byte{"track-audio/abc.mp3": []byte("0123456789")},
		objInfo: map[string]storage.ObjectInfo{
			"track-audio/abc.mp3": {Size: 10},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/stream/track-audio/abc.mp3", nil)
	req.Header.Set("Range", "bytes=1000-2000")
	req = req.WithContext(context.Background())
	w := httptest.NewRecorder()

	source := Source{Storage: m, Key: "track-audio/abc.mp3", Info: m.objInfo["track-audio/abc.mp3"]}
	Serve(w, req, source, ServeOpts{})

	require.Equal(t, http.StatusRequestedRangeNotSatisfiable, w.Code)
	require.Equal(t, "bytes */10", w.Header().Get("Content-Range"))
}

func TestServe_Range_Valid(t *testing.T) {
	m := &mockStorage{
		objData: map[string][]byte{"track-audio/abc.mp3": []byte("0123456789")},
		objInfo: map[string]storage.ObjectInfo{
			"track-audio/abc.mp3": {Size: 10},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/stream/track-audio/abc.mp3", nil)
	req.Header.Set("Range", "bytes=2-5")
	req = req.WithContext(context.Background())
	w := httptest.NewRecorder()

	source := Source{Storage: m, Key: "track-audio/abc.mp3", Info: m.objInfo["track-audio/abc.mp3"]}
	Serve(w, req, source, ServeOpts{})

	require.Equal(t, http.StatusPartialContent, w.Code)
	require.Equal(t, "bytes 2-5/10", w.Header().Get("Content-Range"))
	require.Equal(t, "4", w.Header().Get("Content-Length"))
	require.Equal(t, "2345", w.Body.String())
}

func TestServe_Range_OpenEnded_OutOfBounds(t *testing.T) {
	m := &mockStorage{
		objData: map[string][]byte{"track-audio/abc.mp3": []byte("0123456789")},
		objInfo: map[string]storage.ObjectInfo{
			"track-audio/abc.mp3": {Size: 10},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/stream/track-audio/abc.mp3", nil)
	req.Header.Set("Range", "bytes=500-")
	req = req.WithContext(context.Background())
	w := httptest.NewRecorder()

	source := Source{Storage: m, Key: "track-audio/abc.mp3", Info: m.objInfo["track-audio/abc.mp3"]}
	Serve(w, req, source, ServeOpts{})

	require.Equal(t, http.StatusRequestedRangeNotSatisfiable, w.Code)
}

func TestServe_Range_Suffix_WholeFile(t *testing.T) {
	m := &mockStorage{
		objData: map[string][]byte{"track-audio/abc.mp3": []byte("0123456789")},
		objInfo: map[string]storage.ObjectInfo{
			"track-audio/abc.mp3": {Size: 10},
		},
	}

	// bytes=-500 means "last 500 bytes" = whole file (size 10 < 500).
	// http.ServeContent returns 206 for any satisfiable range request.
	req := httptest.NewRequest(http.MethodGet, "/stream/track-audio/abc.mp3", nil)
	req.Header.Set("Range", "bytes=-500")
	req = req.WithContext(context.Background())
	w := httptest.NewRecorder()

	source := Source{Storage: m, Key: "track-audio/abc.mp3", Info: m.objInfo["track-audio/abc.mp3"]}
	Serve(w, req, source, ServeOpts{})

	require.Equal(t, http.StatusPartialContent, w.Code)
	require.Equal(t, "0123456789", w.Body.String())
}

func TestServe_InvalidRange_Returns416(t *testing.T) {
	m := &mockStorage{
		objData: map[string][]byte{"track-audio/abc.mp3": []byte("0123456789")},
		objInfo: map[string]storage.ObjectInfo{
			"track-audio/abc.mp3": {Size: 10},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/stream/track-audio/abc.mp3", nil)
	req.Header.Set("Range", "bytes=abc-def")
	req = req.WithContext(context.Background())
	w := httptest.NewRecorder()

	source := Source{Storage: m, Key: "track-audio/abc.mp3", Info: m.objInfo["track-audio/abc.mp3"]}
	Serve(w, req, source, ServeOpts{})

	require.Equal(t, http.StatusRequestedRangeNotSatisfiable, w.Code)
}

func TestServe_IfNoneMatch_Returns304(t *testing.T) {
	m := &mockStorage{
		objData: map[string][]byte{"track-audio/abc.mp3": []byte("0123456789")},
		objInfo: map[string]storage.ObjectInfo{
			"track-audio/abc.mp3": {Size: 10, ETag: `"abc123"`},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/stream/track-audio/abc.mp3", nil)
	req.Header.Set("If-None-Match", `"abc123"`)
	req = req.WithContext(context.Background())
	w := httptest.NewRecorder()

	source := Source{Storage: m, Key: "track-audio/abc.mp3", Info: m.objInfo["track-audio/abc.mp3"]}
	Serve(w, req, source, ServeOpts{})

	require.Equal(t, http.StatusNotModified, w.Code)
	require.Empty(t, w.Body.String())
}

func TestServe_Head(t *testing.T) {
	m := &mockStorage{
		objData: map[string][]byte{"track-audio/abc.mp3": []byte("0123456789")},
		objInfo: map[string]storage.ObjectInfo{
			"track-audio/abc.mp3": {Size: 10, ETag: `"abc123"`},
		},
	}

	req := httptest.NewRequest(http.MethodHead, "/stream/track-audio/abc.mp3", nil)
	req = req.WithContext(context.Background())
	w := httptest.NewRecorder()

	source := Source{Storage: m, Key: "track-audio/abc.mp3", Info: m.objInfo["track-audio/abc.mp3"]}
	Serve(w, req, source, ServeOpts{})

	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "10", w.Header().Get("Content-Length"))
	require.Empty(t, w.Body.String())
}

func TestServe_ContentTypePriority_DB_Mime(t *testing.T) {
	m := &mockStorage{
		objData: map[string][]byte{"track-audio/abc.mp3": []byte("0123456789")},
		objInfo: map[string]storage.ObjectInfo{
			"track-audio/abc.mp3": {Size: 10, ContentType: "audio/ogg"},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/stream/track-audio/abc.mp3", nil)
	req = req.WithContext(context.Background())
	w := httptest.NewRecorder()

	// DB mime takes priority over Stat mime
	source := Source{Storage: m, Key: "track-audio/abc.mp3", Info: m.objInfo["track-audio/abc.mp3"], MimeType: "audio/flac"}
	Serve(w, req, source, ServeOpts{})

	require.Equal(t, "audio/flac", w.Header().Get("Content-Type"))
}

func TestServe_ContentTypePriority_Stat_Mime(t *testing.T) {
	m := &mockStorage{
		objData: map[string][]byte{"track-audio/abc.mp3": []byte("0123456789")},
		objInfo: map[string]storage.ObjectInfo{
			"track-audio/abc.mp3": {Size: 10, ContentType: "audio/ogg"},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/stream/track-audio/abc.mp3", nil)
	req = req.WithContext(context.Background())
	w := httptest.NewRecorder()

	// No DB mime, falls back to Stat mime
	source := Source{Storage: m, Key: "track-audio/abc.mp3", Info: m.objInfo["track-audio/abc.mp3"]}
	Serve(w, req, source, ServeOpts{})

	require.Equal(t, "audio/ogg", w.Header().Get("Content-Type"))
}

func TestServe_ContentTypePriority_Extension(t *testing.T) {
	m := &mockStorage{
		objData: map[string][]byte{"track-audio/abc.mp3": []byte("0123456789")},
		objInfo: map[string]storage.ObjectInfo{
			"track-audio/abc.mp3": {Size: 10},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/stream/track-audio/abc.mp3", nil)
	req = req.WithContext(context.Background())
	w := httptest.NewRecorder()

	// No DB mime, no Stat mime, falls back to extension
	source := Source{Storage: m, Key: "track-audio/abc.mp3", Info: m.objInfo["track-audio/abc.mp3"]}
	Serve(w, req, source, ServeOpts{})

	require.Equal(t, "audio/mpeg", w.Header().Get("Content-Type"))
}

func TestServe_Range_ReadsOnlyRequestedBytes(t *testing.T) {
	// Verify no full-object buffering: GetObjectRange should be called with
	// the exact requested range, not the whole file.
	m := &mockStorage{
		objData: map[string][]byte{"track-audio/abc.mp3": []byte("0123456789abcdef0123456789abcdef")},
		objInfo: map[string]storage.ObjectInfo{
			"track-audio/abc.mp3": {Size: 32},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/stream/track-audio/abc.mp3", nil)
	req.Header.Set("Range", "bytes=10-15")
	req = req.WithContext(context.Background())
	w := httptest.NewRecorder()

	source := Source{Storage: m, Key: "track-audio/abc.mp3", Info: m.objInfo["track-audio/abc.mp3"]}
	Serve(w, req, source, ServeOpts{})

	require.Equal(t, http.StatusPartialContent, w.Code)
	require.Len(t, m.ranges, 1)
	require.Equal(t, int64(10), m.ranges[0].Start)
	require.Equal(t, int64(6), m.ranges[0].Length) // 15-10+1 = 6 bytes
	require.Equal(t, "abcdef", w.Body.String())    // data[10:16] = "abcdef"
}

func TestRangeReadSeeker_ContextCancel(t *testing.T) {
	m := &mockStorage{
		objData: map[string][]byte{"track-audio/abc.mp3": []byte("0123456789")},
		objInfo: map[string]storage.ObjectInfo{
			"track-audio/abc.mp3": {Size: 10},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	seeker := NewRangeReadSeeker(m, "track-audio/abc.mp3", 10, ctx)
	_, err := seeker.Read(make([]byte, 10))
	require.ErrorIs(t, err, context.Canceled)
}

func TestServe_CoverUsesSingleRangeRequest(t *testing.T) {
	// A 100 KB cover served via io.Copy's 32 KiB buffer previously made 4
	// sequential S3 GetObjectRange round-trips; with minStreamingChunkSize=256 KiB
	// it must issue exactly 1 ranged request.
	data := make([]byte, 100*1024)
	for i := range data {
		data[i] = byte(i % 251)
	}
	key := "track-covers/01MB0S3NRYRN571F8XR3THCXHX-cover.jpg"
	m := &mockStorage{
		objData: map[string][]byte{key: data},
		objInfo: map[string]storage.ObjectInfo{
			key: {Size: int64(len(data)), ContentType: "image/jpeg"},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/cover", nil)
	w := httptest.NewRecorder()
	Serve(w, req, Source{Storage: m, Key: key, Info: m.objInfo[key]}, ServeOpts{})

	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, len(data), w.Body.Len())
	require.Len(t, m.ranges, 1)
	require.Equal(t, int64(0), m.ranges[0].Start)
	require.Equal(t, int64(len(data)), m.ranges[0].Length)
	require.Equal(t, "public, max-age=31536000, immutable", w.Header().Get("Cache-Control"))
}

func TestIsVersionedFilename(t *testing.T) {
	require.True(t, IsVersionedFilename("01MB0S3NRYRN571F8XR3THCXHX-cover.jpg"))
	require.True(t, IsVersionedFilename("01MB0S3NRYRN571F8XR3THCXHX.jpg"))
	require.True(t, IsVersionedFilename("89d19c79-29a8-49b6-aedd-c27c6aa3acc3.mp3"))
	require.False(t, IsVersionedFilename("cover.jpg"))
	require.False(t, IsVersionedFilename("track-cover-final.jpg"))
	require.False(t, IsVersionedFilename("01MB0S3NRYRN571F8XR3THCXII-cover.jpg")) // 'I' invalid in Crockford Base32
}
