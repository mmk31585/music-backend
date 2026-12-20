package storage

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewS3Storage_RequiresBucket(t *testing.T) {
	_, err := NewS3Storage(context.Background(), S3Config{})
	require.Error(t, err)
	require.EqualError(t, err, "s3 bucket is required")
}

func TestNewS3Storage_StaticCredsBuildsClient(t *testing.T) {
	s, err := NewS3Storage(context.Background(), S3Config{
		Bucket:          "music-media",
		Region:          "us-east-1",
		AccessKeyID:     "AKIA_TEST",
		SecretAccessKey: "secret",
	})
	require.NoError(t, err)
	require.NotNil(t, s)
	require.Equal(t, "music-media", s.bucket)
	require.False(t, s.presign)
	require.Equal(t, "", s.publicURL)
}

func TestNewS3Storage_RoleARNBuildsClient(t *testing.T) {
	s, err := NewS3Storage(context.Background(), S3Config{
		Bucket:  "music-media",
		Region:  "eu-west-1",
		RoleARN: "arn:aws:iam::123456789012:role/muse-uploads",
	})
	require.NoError(t, err)
	require.NotNil(t, s)
	require.Equal(t, "music-media", s.bucket)
}

func TestS3Storage_GetURL_PublicBaseURL(t *testing.T) {
	s := &S3Storage{
		bucket:    "music-media",
		publicURL: "https://cdn.example.com/music-media",
		presign:   false,
	}
	url, err := s.GetURL(context.Background(), "track-audio/abc.mp3")
	require.NoError(t, err)
	require.Equal(t, "https://cdn.example.com/music-media/track-audio/abc.mp3", url)
}

func TestS3Storage_GetURL_NoPublicURLReturnsError(t *testing.T) {
	s := &S3Storage{
		bucket:  "music-media",
		presign: false,
	}
	_, err := s.GetURL(context.Background(), "track-audio/abc.mp3")
	require.Error(t, err)
	require.Contains(t, err.Error(), "no public URL or presign configured")
}

func TestEscapeS3Key(t *testing.T) {
	require.Equal(t,
		"ingestion-audio/draft-1-%D8%B3%D9%84%D8%A7%D9%85%20%231.mp3",
		escapeS3Key("ingestion-audio/draft-1-سلام #1.mp3"),
	)
	require.Equal(t, "catalog-audio/id/simple.mp3", escapeS3Key("catalog-audio/id/simple.mp3"))
}
