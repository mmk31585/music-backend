package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeS3Obj struct {
	data        []byte
	contentType string
}

func TestS3Storage_HTTPContract(t *testing.T) {
	var mu sync.Mutex
	objs := make(map[string]fakeS3Obj)
	var force503 bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		if force503 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}

		key := strings.TrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			objs[key] = fakeS3Obj{data: body, contentType: r.Header.Get("Content-Type")}
			w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(body)))
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			obj, ok := objs[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`<Error><Code>NoSuchKey</Code></Error>`))
				return
			}
			w.Header().Set("Content-Type", obj.contentType)
			w.Header().Set("Accept-Ranges", "bytes")
			if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
				parts := strings.Split(strings.TrimPrefix(rng, "bytes="), "-")
				start, _ := strconv.Atoi(parts[0])
				end := len(obj.data) - 1
				if len(parts) > 1 && parts[1] != "" {
					end, _ = strconv.Atoi(parts[1])
				}
				if start >= len(obj.data) || end < start {
					w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
					return
				}
				if end >= len(obj.data) {
					end = len(obj.data) - 1
				}
				slice := obj.data[start : end+1]
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(obj.data)))
				w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(slice)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(obj.data)
		case http.MethodDelete:
			delete(objs, key)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	s, err := NewS3Storage(context.Background(), S3Config{
		Bucket:          "muse-test",
		Region:          "us-east-1",
		Endpoint:        srv.URL,
		AccessKeyID:     "test-key",
		SecretAccessKey: "test-secret",
		UsePathStyle:    true,
	})
	require.NoError(t, err)

	ctx := context.Background()
	audioBytes := bytes.Repeat([]byte("RIFF"), 512) // 2048 bytes
	err = s.Upload(ctx, "tracks/c6.wav", bytes.NewReader(audioBytes), int64(len(audioBytes)), "audio/wav")
	require.NoError(t, err)

	// Full GET + checksum
	rc, err := s.GetObject(ctx, "tracks/c6.wav")
	require.NoError(t, err)
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	require.NoError(t, err)
	require.Equal(t, len(audioBytes), len(got))
	require.Equal(t, sha256.Sum256(audioBytes), sha256.Sum256(got))

	// Range GET (206)
	rcR, err := s.GetObjectRange(ctx, "tracks/c6.wav", 0, 1024)
	require.NoError(t, err)
	gotR, err := io.ReadAll(rcR)
	_ = rcR.Close()
	require.NoError(t, err)
	require.Len(t, gotR, 1024)

	// Missing object
	_, err = s.GetObject(ctx, "tracks/missing.wav")
	require.Error(t, err)

	// Storage unavailable (503)
	mu.Lock()
	force503 = true
	mu.Unlock()
	_, err = s.GetObject(ctx, "tracks/c6.wav")
	require.Error(t, err)

	mu.Lock()
	force503 = false
	mu.Unlock()

	// Delete & confirm 404
	require.NoError(t, s.Delete(ctx, "tracks/c6.wav"))
	_, err = s.GetObject(ctx, "tracks/c6.wav")
	require.Error(t, err)
}
