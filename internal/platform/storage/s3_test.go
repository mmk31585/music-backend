package storage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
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

func TestOIDCCredentialsCache_CallsSTSOnce(t *testing.T) {
	var calls atomic.Int32
	exp := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<AssumeRoleWithWebIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/">
  <AssumeRoleWithWebIdentityResult>
    <Credentials>
      <AccessKeyId>ASIA_TEST</AccessKeyId>
      <SecretAccessKey>secret_test</SecretAccessKey>
      <SessionToken>token_test</SessionToken>
      <Expiration>` + exp + `</Expiration>
    </Credentials>
  </AssumeRoleWithWebIdentityResult>
</AssumeRoleWithWebIdentityResponse>`))
	}))
	defer srv.Close()

	stsClient := sts.New(sts.Options{
		Region:       "us-east-1",
		BaseEndpoint: aws.String(srv.URL),
		HTTPClient:   srv.Client(),
	})
	cached := aws.NewCredentialsCache(&oidcCredentialProvider{
		roleARN:   "arn:aws:iam::123456789012:role/muse-uploads",
		stsClient: stsClient,
	}, func(o *aws.CredentialsCacheOptions) {
		o.ExpiryWindow = 5 * time.Minute
	})

	ctx := WithOIDCToken(context.Background(), "fake-oidc-token")
	for i := 0; i < 5; i++ {
		creds, err := cached.Retrieve(ctx)
		require.NoError(t, err)
		require.Equal(t, "ASIA_TEST", creds.AccessKeyID)
	}
	require.Equal(t, int32(1), calls.Load(), "STS AssumeRoleWithWebIdentity must be cached across calls")
}
