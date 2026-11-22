package config

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

type StorageConfig struct {
	Driver     string
	StreamMode string // "redirect" or "proxy"

	Local LocalStorageConfig
	S3    S3StorageConfig
}

type LocalStorageConfig struct {
	BaseDir string
	BaseURL string
}

type S3StorageConfig struct {
	Bucket          string
	Region          string
	Endpoint        string
	AccessKeyID     string
	SecretAccessKey string
	RoleARN         string
	AccountID       string
	PublicBaseURL   string
	UsePathStyle    bool
	PresignURLs     bool
	PresignTTL      time.Duration
}

func loadStorageConfig() (StorageConfig, error) {
	driver := os.Getenv("STORAGE_DRIVER")
	if driver == "" {
		driver = "local"
	}
	localBaseDir := os.Getenv("STORAGE_LOCAL_BASE_DIR")
	if localBaseDir == "" {
		// On Vercel, use /tmp for writable filesystem
		if os.Getenv("VERCEL") == "1" {
			localBaseDir = "/tmp/uploads"
		} else {
			localBaseDir = "uploads"
		}
	}
	localBaseURL := os.Getenv("STORAGE_LOCAL_BASE_URL")
	if localBaseURL == "" {
		localBaseURL = "/uploads"
	}
	region := os.Getenv("S3_REGION")
	if region == "" {
		region = os.Getenv("AWS_REGION")
	}
	if region == "" {
		region = "us-east-1"
	}

	bucket := os.Getenv("S3_BUCKET")
	if bucket == "" {
		bucket = os.Getenv("S3_BUCKET_NAME")
	}
	if bucket == "" {
		if arn := os.Getenv("AWS_RESOURCE_ARN"); arn != "" {
			parts := strings.Split(arn, ":::")
			if len(parts) == 2 {
				bucket = parts[1]
			}
		}
	}

	usePathStyle := false
	if v := os.Getenv("S3_USE_PATH_STYLE"); v != "" {
		switch v {
		case "true", "TRUE", "1", "yes", "YES", "y", "Y":
			usePathStyle = true
		}
	}
	// Default to presigned URLs since production S3 buckets are private.
	// Explicitly set S3_PRESIGN_URLS=false to use PublicBaseURL instead.
	presignURLs := true
	if v := os.Getenv("S3_PRESIGN_URLS"); v != "" {
		switch v {
		case "false", "FALSE", "0", "no", "NO", "n", "N":
			presignURLs = false
		}
	}
	presignTTL := 900
	if v := os.Getenv("S3_PRESIGN_TTL_SECONDS"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			presignTTL = parsed
		}
	}

	cfg := StorageConfig{
		Driver: driver,

		Local: LocalStorageConfig{
			BaseDir: localBaseDir,
			BaseURL: localBaseURL,
		},

		S3: S3StorageConfig{
			Bucket:          bucket,
			Region:          region,
			Endpoint:        os.Getenv("S3_ENDPOINT"),
			AccessKeyID:     os.Getenv("S3_ACCESS_KEY_ID"),
			SecretAccessKey: os.Getenv("S3_SECRET_ACCESS_KEY"),
			RoleARN:         os.Getenv("AWS_ROLE_ARN"),
			AccountID:       os.Getenv("AWS_ACCOUNT_ID"),
			PublicBaseURL:   os.Getenv("S3_PUBLIC_BASE_URL"),
			UsePathStyle:    usePathStyle,
			PresignURLs:     presignURLs,
			PresignTTL:      time.Duration(presignTTL) * time.Second,
		},
	}

	// StreamMode: "redirect" serves 302 to presigned URL (production S3), "proxy"
	// streams bytes through the Go backend (local dev / fallback). Default: redirect
	// when S3 with presigned URLs, otherwise proxy.
	streamMode := os.Getenv("STREAM_MODE")
	if streamMode == "" {
		if driver == "s3" && presignURLs {
			streamMode = "redirect"
		} else {
			streamMode = "proxy"
		}
	}
	switch streamMode {
	case "redirect", "proxy":
		// valid
	default:
		return StorageConfig{}, errors.New("STREAM_MODE must be 'redirect' or 'proxy'")
	}
	cfg.StreamMode = streamMode

	if err := cfg.Validate(); err != nil {
		return StorageConfig{}, err
	}

	return cfg, nil
}

// Validate checks the storage configuration for consistency. For the S3
// driver, either presigned URLs or a public base URL must be configured,
// otherwise GetURL cannot produce a usable URL at request time.
func (cfg StorageConfig) Validate() error {
	if cfg.Driver == "s3" {
		if !cfg.S3.PresignURLs && cfg.S3.PublicBaseURL == "" {
			return errors.New("S3 storage requires either S3_PRESIGN_URLS=true or S3_PUBLIC_BASE_URL to be set; GetURL cannot produce a URL otherwise")
		}
		if cfg.S3.Bucket == "" {
			return errors.New("S3 storage requires S3_BUCKET (or S3_BUCKET_NAME / AWS_RESOURCE_ARN) to be set")
		}
	}
	return nil
}
