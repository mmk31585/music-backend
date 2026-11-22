package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStorageConfig_Validate_S3_RequiresPresignOrPublicURL(t *testing.T) {
	// S3 with presign=true → valid
	cfg := StorageConfig{
		Driver: "s3",
		S3: S3StorageConfig{
			Bucket:      "music-media",
			PresignURLs: true,
			PresignTTL:  900 * time.Second,
		},
	}
	require.NoError(t, cfg.Validate())

	// S3 with PublicBaseURL → valid
	cfg = StorageConfig{
		Driver: "s3",
		S3: S3StorageConfig{
			Bucket:        "music-media",
			PresignURLs:   false,
			PublicBaseURL: "https://cdn.example.com/music-media",
		},
	}
	require.NoError(t, cfg.Validate())

	// S3 with neither presign nor PublicBaseURL → invalid
	cfg = StorageConfig{
		Driver: "s3",
		S3: S3StorageConfig{
			Bucket:        "music-media",
			PresignURLs:   false,
			PublicBaseURL: "",
		},
	}
	require.Error(t, cfg.Validate())
	require.Contains(t, cfg.Validate().Error(), "S3_PRESIGN_URLS")

	// S3 with no bucket → invalid
	cfg = StorageConfig{
		Driver: "s3",
		S3: S3StorageConfig{
			PresignURLs: true,
		},
	}
	require.Error(t, cfg.Validate())
	require.Contains(t, cfg.Validate().Error(), "S3_BUCKET")

	// Local driver → always valid
	cfg = StorageConfig{
		Driver: "local",
		Local: LocalStorageConfig{
			BaseDir: t.TempDir(),
			BaseURL: "/uploads",
		},
	}
	require.NoError(t, cfg.Validate())
}

func TestStorageConfig_StreamMode_Defaults(t *testing.T) {
	// S3 with presign → default redirect
	t.Setenv("STORAGE_DRIVER", "s3")
	t.Setenv("S3_BUCKET", "music-media")
	t.Setenv("S3_PRESIGN_URLS", "true")
	cfg, err := loadStorageConfig()
	require.NoError(t, err)
	require.Equal(t, "redirect", cfg.StreamMode)

	// S3 without presign → default proxy (needs PublicBaseURL to be valid)
	t.Setenv("STORAGE_DRIVER", "s3")
	t.Setenv("S3_BUCKET", "music-media")
	t.Setenv("S3_PRESIGN_URLS", "false")
	t.Setenv("S3_PUBLIC_BASE_URL", "https://cdn.example.com/music-media")
	cfg, err = loadStorageConfig()
	require.NoError(t, err)
	require.Equal(t, "proxy", cfg.StreamMode)

	// Local driver → default proxy
	t.Setenv("STORAGE_DRIVER", "local")
	cfg, err = loadStorageConfig()
	require.NoError(t, err)
	require.Equal(t, "proxy", cfg.StreamMode)
}

func TestStorageConfig_StreamMode_Explicit(t *testing.T) {
	// Explicit STREAM_MODE=redirect overrides default
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STREAM_MODE", "redirect")
	cfg, err := loadStorageConfig()
	require.NoError(t, err)
	require.Equal(t, "redirect", cfg.StreamMode)

	// Explicit STREAM_MODE=proxy overrides default
	t.Setenv("STORAGE_DRIVER", "s3")
	t.Setenv("S3_BUCKET", "music-media")
	t.Setenv("S3_PRESIGN_URLS", "true")
	t.Setenv("STREAM_MODE", "proxy")
	cfg, err = loadStorageConfig()
	require.NoError(t, err)
	require.Equal(t, "proxy", cfg.StreamMode)
}

func TestStorageConfig_StreamMode_Invalid(t *testing.T) {
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("STREAM_MODE", "invalid")
	_, err := loadStorageConfig()
	require.Error(t, err)
	require.Contains(t, err.Error(), "STREAM_MODE must be 'redirect' or 'proxy'")
}
