package storage

import (
	"context"
	"errors"
	"io"
	"time"
)

// ErrNotFound is returned when a storage object does not exist.
var ErrNotFound = errors.New("object not found")

// ObjectInfo describes metadata about a stored object.
type ObjectInfo struct {
	Size        int64
	ETag        string
	ContentType string
	ModTime     time.Time
}

type Storage interface {
	Upload(ctx context.Context, key string, reader io.Reader, size int64, contentType string) error
	Get(ctx context.Context, key string) ([]byte, error)
	GetObject(ctx context.Context, key string) (io.ReadCloser, error)
	GetObjectRange(ctx context.Context, key string, start, length int64) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
	Exists(ctx context.Context, key string) (bool, error)
	Stat(ctx context.Context, key string) (ObjectInfo, error)
	GetURL(ctx context.Context, key string) (string, error)
	Copy(ctx context.Context, srcKey, dstKey string) error
	// PresignPut returns a time-limited presigned PUT URL for direct client-to-S3 upload.
	PresignPut(ctx context.Context, key string, contentType string, ttl time.Duration) (string, error)
}
