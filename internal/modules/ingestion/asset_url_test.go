package ingestion

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
)

type assetURLStubStorage struct {
	platformstorage.Storage
	prefix string
}

func (s *assetURLStubStorage) GetURL(_ context.Context, key string) (string, error) {
	return s.prefix + key + "?fresh=1", nil
}

func TestResolveAssetURL(t *testing.T) {
	svc := &Service{storage: &assetURLStubStorage{prefix: "https://cdn.example.com/"}}
	ctx := context.Background()

	// Expired S3 presigned URL for an embedded cover gets re-signed cleanly (query string stripped)
	expired := "https://bucket.s3.us-east-1.amazonaws.com/track-covers/draft123-cover.jpg?X-Amz-Expires=3600&X-Amz-Signature=dead"
	require.Equal(t, "https://cdn.example.com/track-covers/draft123-cover.jpg?fresh=1", svc.resolveAssetURL(ctx, expired))

	// Bare storage key gets resolved
	require.Equal(t, "https://cdn.example.com/enrichment-images/draft123-album-cover.jpg?fresh=1", svc.resolveAssetURL(ctx, "enrichment-images/draft123-album-cover.jpg"))

	// External Spotify URL is left untouched
	ext := "https://i.scdn.co/image/ab67616d0000b273123456"
	require.Equal(t, ext, svc.resolveAssetURL(ctx, ext))
}
