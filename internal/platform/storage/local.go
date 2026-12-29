package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type LocalConfig struct {
	BaseDir string
	BaseURL string
}

type LocalStorage struct {
	baseDir string
	baseURL string
}

func NewLocalStorage(cfg LocalConfig) (*LocalStorage, error) {
	if cfg.BaseDir == "" {
		return nil, errors.New("local storage base dir is required")
	}

	// NOTE: Do NOT create the directory here. Serverless environments (Vercel)
	// have a read-only filesystem; MkdirAll would crash at startup. Directories
	// are created lazily on first write (Upload/Copy) via os.MkdirAll.
	return &LocalStorage{
		baseDir: cfg.BaseDir,
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
	}, nil
}

func (s *LocalStorage) Upload(ctx context.Context, key string, reader io.Reader, size int64, contentType string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	path, err := s.safePath(key)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}

	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	_, err = io.Copy(file, reader)
	return err
}

func (s *LocalStorage) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	path, err := s.safePath(key)
	if err != nil {
		return err
	}

	err = os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	return err
}

func (s *LocalStorage) Exists(ctx context.Context, key string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	path, err := s.safePath(key)
	if err != nil {
		return false, err
	}

	_, err = os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	return true, nil
}

// Stat returns metadata for a local file. It returns ErrNotFound when the
// file does not exist. Keys are sanitized via safePath to prevent path
// traversal and absolute paths.
func (s *LocalStorage) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return ObjectInfo{}, err
	}

	path, err := s.safePath(key)
	if err != nil {
		return ObjectInfo{}, err
	}

	fi, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ObjectInfo{}, ErrNotFound
		}
		return ObjectInfo{}, err
	}

	info := ObjectInfo{
		Size:    fi.Size(),
		ModTime: fi.ModTime(),
	}

	return info, nil
}

func (s *LocalStorage) GetURL(ctx context.Context, key string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	key = strings.TrimLeft(key, "/")

	if s.baseURL == "" {
		return "", errors.New("no base URL configured for local storage; cannot generate URL for key " + key)
	}

	return s.baseURL + "/" + key, nil
}

// PresignPut for local storage returns the direct file URL (local dev fallback).
func (s *LocalStorage) PresignPut(ctx context.Context, key string, contentType string, ttl time.Duration) (string, error) {
	return s.baseURL + "/" + key, nil
}

func (s *LocalStorage) Get(ctx context.Context, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	path, err := s.safePath(key)
	if err != nil {
		return nil, err
	}

	return os.ReadFile(path)
}

// GetObject returns an io.ReadCloser for streaming files from local storage.
// The caller must close the returned reader.
func (s *LocalStorage) GetObject(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	path, err := s.safePath(key)
	if err != nil {
		return nil, err
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	return f, nil
}

// GetObjectRange returns an io.ReadCloser for streaming a byte range from local file.
// If length <= 0, reads from start to end of file.
func (s *LocalStorage) GetObjectRange(ctx context.Context, key string, start, length int64) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	path, err := s.safePath(key)
	if err != nil {
		return nil, err
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	if start > 0 {
		_, err = f.Seek(start, io.SeekStart)
		if err != nil {
			_ = f.Close()
			return nil, err
		}
	}

	if length > 0 {
		return io.NopCloser(io.LimitReader(f, length)), nil
	}

	return f, nil
}

func (s *LocalStorage) Copy(ctx context.Context, srcKey, dstKey string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	srcPath, err := s.safePath(srcKey)
	if err != nil {
		return err
	}

	dstPath, err := s.safePath(dstKey)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(dstPath), 0755); err != nil {
		return err
	}

	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	dst, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	defer func() { _ = dst.Close() }()

	_, err = io.Copy(dst, src)
	return err
}

func (s *LocalStorage) safePath(key string) (string, error) {
	// Strip leading slashes so keys like "/uploads/..." are treated as relative.
	key = strings.TrimLeft(key, "/")

	cleanKey := filepath.Clean(key)

	if cleanKey == "." || cleanKey == "" {
		return "", errors.New("invalid storage key")
	}

	if strings.HasPrefix(cleanKey, "..") || filepath.IsAbs(cleanKey) {
		return "", errors.New("invalid storage key")
	}

	return filepath.Join(s.baseDir, cleanKey), nil
}
