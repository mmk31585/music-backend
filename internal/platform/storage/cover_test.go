package storage

import (
	"context"
	"fmt"
	"io"
	"testing"
	"time"
)

type signingStubStorage struct {
	calls int
}

func (s *signingStubStorage) Upload(context.Context, string, io.Reader, int64, string) error {
	return nil
}
func (s *signingStubStorage) Get(context.Context, string) ([]byte, error) { return nil, nil }
func (s *signingStubStorage) GetObject(context.Context, string) (io.ReadCloser, error) {
	return nil, nil
}
func (s *signingStubStorage) GetObjectRange(context.Context, string, int64, int64) (io.ReadCloser, error) {
	return nil, nil
}
func (s *signingStubStorage) Delete(context.Context, string) error        { return nil }
func (s *signingStubStorage) Exists(context.Context, string) (bool, error) { return true, nil }
func (s *signingStubStorage) PresignPut(context.Context, string, string, time.Duration) (string, error) {
	return "", nil
}
func (s *signingStubStorage) Copy(context.Context, string, string) error  { return nil }
func (s *signingStubStorage) Stat(context.Context, string) (ObjectInfo, error) {
	return ObjectInfo{}, nil
}
func (s *signingStubStorage) GetURL(_ context.Context, key string) (string, error) {
	s.calls++
	return fmt.Sprintf("https://cdn.example.com/%s?X-Amz-Expires=900&sig=v%d", key, s.calls), nil
}

func TestExtractCoverObjectKey(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "raw key",
			raw:  "catalog-external-images/abc-track.jpg",
			want: "catalog-external-images/abc-track.jpg",
		},
		{
			name: "presigned s3 url with bucket path",
			raw:  "https://s3.amazonaws.com/my-bucket/catalog-external-images/abc-track.jpg?X-Amz-Expires=900&X-Amz-Signature=deadbeef",
			want: "catalog-external-images/abc-track.jpg",
		},
		{
			name: "virtual-hosted s3 url",
			raw:  "https://my-bucket.s3.us-east-1.amazonaws.com/catalog-covers/123/cover.jpg?X-Amz-Expires=900",
			want: "catalog-covers/123/cover.jpg",
		},
		{
			name: "local uploads path",
			raw:  "/uploads/catalog-covers/123/cover.jpg",
			want: "catalog-covers/123/cover.jpg",
		},
		{
			name: "external cdn url left alone",
			raw:  "https://i.scdn.co/image/ab67616d0000b273123456",
			want: "",
		},
		{
			name: "empty",
			raw:  "",
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractCoverObjectKey(tc.raw)
			if got != tc.want {
				t.Fatalf("ExtractCoverObjectKey(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestResolveCoverURL_FreshSignatureOnEachRead(t *testing.T) {
	st := &signingStubStorage{}
	key := "catalog-external-images/abc-track.jpg"

	first := ResolveCoverURL(context.Background(), st, key, "")
	second := ResolveCoverURL(context.Background(), st, key, "")

	if first == second {
		t.Fatalf("expected fresh signed URL on each read, got identical %q", first)
	}
	if st.calls != 2 {
		t.Fatalf("expected 2 GetURL calls, got %d", st.calls)
	}
}

func TestResolveCoverURL_ReSignsLegacyPresignedFallback(t *testing.T) {
	st := &signingStubStorage{}
	dead := "https://my-bucket.s3.amazonaws.com/catalog-external-images/old-track.jpg?X-Amz-Expires=900&X-Amz-Signature=expired"

	got := ResolveCoverURL(context.Background(), st, "", dead)
	want := "https://cdn.example.com/catalog-external-images/old-track.jpg?X-Amz-Expires=900&sig=v1"
	if got != want {
		t.Fatalf("ResolveCoverURL legacy fallback = %q, want %q", got, want)
	}
}

func TestResolveCoverURL_KeepsNonExpiringAbsoluteURL(t *testing.T) {
	st := &signingStubStorage{}
	external := "https://i.scdn.co/image/ab67616d0000b273123456"

	got := ResolveCoverURL(context.Background(), st, "", external)
	if got != external {
		t.Fatalf("ResolveCoverURL external = %q, want %q", got, external)
	}
	if st.calls != 0 {
		t.Fatalf("expected 0 GetURL calls for non-expiring external URL, got %d", st.calls)
	}
}
