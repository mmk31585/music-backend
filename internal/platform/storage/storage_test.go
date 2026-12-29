package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"github.com/stretchr/testify/require"
)

func TestLocalStorage_Stat_Existing(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalStorage(LocalConfig{BaseDir: dir, BaseURL: "http://localhost/uploads"})
	require.NoError(t, err)

	// Create a file
	key := "track-audio/abc.mp3"
	content := []byte("hello world")
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, key)), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, key), content, 0644))

	info, err := s.Stat(context.Background(), key)
	require.NoError(t, err)
	require.Equal(t, int64(len(content)), info.Size)
	require.True(t, info.ModTime.Before(time.Now().Add(time.Second)))
	require.True(t, info.ModTime.After(time.Now().Add(-time.Second)))
}

func TestLocalStorage_Stat_NotFound(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalStorage(LocalConfig{BaseDir: dir, BaseURL: "http://localhost/uploads"})
	require.NoError(t, err)

	_, err = s.Stat(context.Background(), "nonexistent/file.mp3")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestLocalStorage_Stat_Traversal(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalStorage(LocalConfig{BaseDir: dir, BaseURL: "http://localhost/uploads"})
	require.NoError(t, err)

	traversalKeys := []string{
		"../secret",
		"/etc/passwd",
		"../../etc/passwd",
		"track/../../secret",
		"..",
		"",
	}

	for _, key := range traversalKeys {
		_, err := s.Stat(context.Background(), key)
		require.Error(t, err, "key %q should be rejected", key)
	}
}

func TestLocalStorage_GetObjectRange_WholeFile(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalStorage(LocalConfig{BaseDir: dir, BaseURL: "http://localhost/uploads"})
	require.NoError(t, err)

	key := "track-audio/abc.mp3"
	content := []byte("0123456789")
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, key)), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, key), content, 0644))

	rc, err := s.GetObjectRange(context.Background(), key, 0, 0) // length <= 0 → to EOF
	require.NoError(t, err)
	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.Equal(t, content, data)
}

func TestLocalStorage_GetObjectRange_Start0(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalStorage(LocalConfig{BaseDir: dir, BaseURL: "http://localhost/uploads"})
	require.NoError(t, err)

	key := "track-audio/abc.mp3"
	content := []byte("0123456789")
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, key)), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, key), content, 0644))

	rc, err := s.GetObjectRange(context.Background(), key, 0, 5)
	require.NoError(t, err)
	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.Equal(t, []byte("01234"), data)
}

func TestLocalStorage_GetObjectRange_LastByte(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalStorage(LocalConfig{BaseDir: dir, BaseURL: "http://localhost/uploads"})
	require.NoError(t, err)

	key := "track-audio/abc.mp3"
	content := []byte("0123456789")
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, key)), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, key), content, 0644))

	rc, err := s.GetObjectRange(context.Background(), key, 9, 1)
	require.NoError(t, err)
	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.Equal(t, []byte("9"), data)
}

func TestLocalStorage_GetObjectRange_LengthBeyondEOF(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalStorage(LocalConfig{BaseDir: dir, BaseURL: "http://localhost/uploads"})
	require.NoError(t, err)

	key := "track-audio/abc.mp3"
	content := []byte("0123456789")
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, key)), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, key), content, 0644))

	// Request length beyond EOF → should return up to EOF
	rc, err := s.GetObjectRange(context.Background(), key, 5, 100)
	require.NoError(t, err)
	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.Equal(t, []byte("56789"), data)
}

func TestLocalStorage_GetObjectRange_StartBeyondEOF(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalStorage(LocalConfig{BaseDir: dir, BaseURL: "http://localhost/uploads"})
	require.NoError(t, err)

	key := "track-audio/abc.mp3"
	content := []byte("0123456789")
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, key)), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, key), content, 0644))

	rc, err := s.GetObjectRange(context.Background(), key, 100, 10)
	require.NoError(t, err)
	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.Empty(t, data)
}

func TestLocalStorage_GetObjectRange_NotFound(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalStorage(LocalConfig{BaseDir: dir, BaseURL: "http://localhost/uploads"})
	require.NoError(t, err)

	_, err = s.GetObjectRange(context.Background(), "nonexistent/file.mp3", 0, 10)
	require.Error(t, err)
}

func TestLocalStorage_Exists_Existing(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalStorage(LocalConfig{BaseDir: dir, BaseURL: "http://localhost/uploads"})
	require.NoError(t, err)

	key := "track-audio/abc.mp3"
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, key)), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, key), []byte("data"), 0644))

	exists, err := s.Exists(context.Background(), key)
	require.NoError(t, err)
	require.True(t, exists)
}

func TestLocalStorage_Exists_NotFound(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalStorage(LocalConfig{BaseDir: dir, BaseURL: "http://localhost/uploads"})
	require.NoError(t, err)

	exists, err := s.Exists(context.Background(), "nonexistent/file.mp3")
	require.NoError(t, err)
	require.False(t, exists)
}

func TestIsS3NotFound_TypedErrors(t *testing.T) {
	// smithy.APIError with NotFound code
	apiErr := &smithy.GenericAPIError{
		Code:    "NotFound",
		Message: "The specified key does not exist.",
	}
	require.True(t, isS3NotFound(apiErr))

	// smithy.APIError with NoSuchKey code
	apiErr = &smithy.GenericAPIError{
		Code:    "NoSuchKey",
		Message: "The specified key does not exist.",
	}
	require.True(t, isS3NotFound(apiErr))

	// smithy.APIError with NoSuchBucket code
	apiErr = &smithy.GenericAPIError{
		Code:    "NoSuchBucket",
		Message: "The specified bucket does not exist.",
	}
	require.True(t, isS3NotFound(apiErr))

	// smithy.APIError with a transient error code → NOT not-found
	apiErr = &smithy.GenericAPIError{
		Code:    "SlowDown",
		Message: "Please reduce your request rate.",
	}
	require.False(t, isS3NotFound(apiErr))

	// smithy.APIError with AccessDenied → NOT not-found
	apiErr = &smithy.GenericAPIError{
		Code:    "AccessDenied",
		Message: "Access Denied",
	}
	require.False(t, isS3NotFound(apiErr))

	// smithy.APIError with 503 → NOT not-found
	apiErr = &smithy.GenericAPIError{
		Code:    "ServiceUnavailable",
		Message: "Service Unavailable",
	}
	require.False(t, isS3NotFound(apiErr))

	// types.NoSuchKey
	noSuchKey := &types.NoSuchKey{}
	require.True(t, isS3NotFound(noSuchKey))

	// Generic error → NOT not-found
	require.False(t, isS3NotFound(errors.New("some random error")))

	// nil → NOT not-found
	require.False(t, isS3NotFound(nil))
}
