package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mmk31585/music-backend/internal/common/validator"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubAvatarStorage struct {
	signErr error
}

func (s *stubAvatarStorage) Upload(context.Context, string, io.Reader, int64, string) error {
	return nil
}
func (s *stubAvatarStorage) Get(context.Context, string) ([]byte, error) { return nil, nil }
func (s *stubAvatarStorage) GetObject(context.Context, string) (io.ReadCloser, error) {
	return nil, nil
}
func (s *stubAvatarStorage) GetObjectRange(context.Context, string, int64, int64) (io.ReadCloser, error) {
	return nil, nil
}
func (s *stubAvatarStorage) Delete(context.Context, string) error         { return nil }
func (s *stubAvatarStorage) Exists(context.Context, string) (bool, error) { return true, nil }
func (s *stubAvatarStorage) Stat(context.Context, string) (platformstorage.ObjectInfo, error) {
	return platformstorage.ObjectInfo{}, nil
}
func (s *stubAvatarStorage) GetURL(_ context.Context, key string) (string, error) {
	if s.signErr != nil {
		return "", s.signErr
	}
	return "https://cdn.example.com/" + key + "?X-Amz-Expires=3600&sig=fresh", nil
}
func (s *stubAvatarStorage) Copy(context.Context, string, string) error { return nil }
func (s *stubAvatarStorage) PresignPut(context.Context, string, string, time.Duration) (string, error) {
	return "", nil
}

func TestResolveAvatarURL(t *testing.T) {
	str := func(s string) *string { return &s }
	st := &stubAvatarStorage{}
	failingSt := &stubAvatarStorage{signErr: errors.New("storage down")}

	tests := []struct {
		name string
		st   platformstorage.Storage
		raw  *string
		want *string
	}{
		{name: "nil input", st: st, raw: nil, want: nil},
		{name: "empty input", st: st, raw: str("   "), want: nil},
		{name: "preset path", st: st, raw: str("/assets/avatars/cat.png"), want: str("/assets/avatars/cat.png")},
		{name: "google https url passthrough", st: st, raw: str("https://lh3.googleusercontent.com/a/photo.jpg"), want: str("https://lh3.googleusercontent.com/a/photo.jpg")},
		{name: "expired presigned avatar resigned", st: st, raw: str("https://s3.example.com/bucket/avatars/u1.png?X-Amz-Expires=900&X-Amz-Signature=old"), want: str("https://cdn.example.com/avatars/u1.png?X-Amz-Expires=3600&sig=fresh")},
		{name: "raw s3 key signed", st: st, raw: str("avatars/u1.png"), want: str("https://cdn.example.com/avatars/u1.png?X-Amz-Expires=3600&sig=fresh")},
		{name: "raw s3 key without storage returns nil", st: nil, raw: str("avatars/u1.png"), want: nil},
		{name: "raw s3 key with signing failure returns nil", st: failingSt, raw: str("avatars/u1.png"), want: nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveAvatarURL(context.Background(), tc.st, tc.raw)
			if tc.want == nil {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, *tc.want, *got)
		})
	}
}

type fakeGoogleSyncRepo struct {
	*fakeGoogleRepo
	synced bool
	syncID string
}

func (f *fakeGoogleSyncRepo) BackfillUserProfileFromGoogle(_ context.Context, userID string, identity GoogleIdentity) (User, error) {
	f.synced = true
	f.syncID = userID
	for sub, u := range f.bySub {
		if u.ID == userID {
			if u.AvatarURL == nil || *u.AvatarURL == "" {
				pic := identity.Picture
				u.AvatarURL = &pic
			}
			if u.DisplayName == "" || u.DisplayName == u.Username {
				u.DisplayName = identity.Name
			}
			f.bySub[sub] = u
			return u, nil
		}
	}
	return User{}, errors.New("not found")
}

func TestGoogleAuthService_BackfillsExistingUserProfile(t *testing.T) {
	tokens := NewTokenManager("access-secret-12345678901234567890", "refresh-secret-12345678901234567890", 15*time.Minute, 30*24*time.Hour)
	authRepo := &fakeSessionAuthRepo{}
	authSvc := NewService(authRepo, tokens)

	base := newFakeGoogleRepo()
	base.bySub["sub-existing"] = User{
		ID:          "11111111-1111-1111-1111-111111111111",
		Email:       "ali@example.com",
		Username:    "ali",
		DisplayName: "ali",
		AvatarURL:   nil,
		Role:        UserRoleListener,
		IsActive:    true,
		Status:      UserStatusActive,
	}
	syncRepo := &fakeGoogleSyncRepo{fakeGoogleRepo: base}

	svc := NewGoogleAuthServiceWithVerifier(authSvc, authRepo, syncRepo, func(_ context.Context, _ string) (*GoogleIdentity, error) {
		return &GoogleIdentity{
			Subject:       "sub-existing",
			Email:         "ali@example.com",
			EmailVerified: true,
			Name:          "Ali Karimi",
			Picture:       "https://lh3.googleusercontent.com/ali.jpg",
		}, nil
	}, nil)

	resp, err := svc.LoginWithGoogle(context.Background(), "token", "ua", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, resp.IsNewUser)
	assert.True(t, syncRepo.synced)
	assert.Equal(t, "Ali Karimi", resp.User.DisplayName)
	require.NotNil(t, resp.User.AvatarURL)
	assert.Equal(t, "https://lh3.googleusercontent.com/ali.jpg", *resp.User.AvatarURL)
}

type fakeStatsAuthRepo struct {
	stubServiceRepo
	user  User
	stats UserProfileStats
}

func (f *fakeStatsAuthRepo) FindUserByID(_ context.Context, _ string) (User, error) {
	return f.user, nil
}

func (f *fakeStatsAuthRepo) FindPublicUser(_ context.Context, _ string) (User, error) {
	return f.user, nil
}

func (f *fakeStatsAuthRepo) GetUserProfileStats(_ context.Context, _, _ string) (UserProfileStats, error) {
	return f.stats, nil
}

func TestProfileRoutes_MeAndPublicProfile(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rawKey := "avatars/user-42.jpg"
	coverKey := "catalog-covers/track-9.jpg"
	artistName := "Googoosh"
	now := time.Now().UTC()

	repo := &fakeStatsAuthRepo{
		user: User{
			ID:          "42424242-4242-4242-4242-424242424242",
			Username:    "sara",
			DisplayName: "Sara M",
			AvatarURL:   &rawKey,
			Role:        UserRoleListener,
			IsActive:    true,
			Status:      UserStatusActive,
			CreatedAt:   now,
			UpdatedAt:   now,
		},
		stats: UserProfileStats{
			FollowerCount:  12,
			FollowingCount: 7,
			LikedCount:     33,
			PlaylistCount:  5,
			CurrentTrack: &CurrentTrackSummary{
				ID:         "track-9",
				Title:      "Pol",
				ArtistName: &artistName,
				CoverKey:   &coverKey,
				UpdatedAt:  now,
			},
		},
	}

	svc := NewService(repo, newTestTokenManager())
	svc.SetStorage(&stubAvatarStorage{})
	h := NewHandler(svc, validator.New())

	r := gin.New()
	api := r.Group("/api/v1")
	authMW := func(c *gin.Context) {
		c.Set(UserIDContextKey, repo.user.ID)
		c.Next()
	}
	RegisterRoutes(api, h, authMW, authMW, nil, authMW)

	for _, path := range []string{"/api/v1/auth/me", "/api/v1/users/me"} {
		t.Run(path, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, path, nil)
			r.ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code)
			var env struct {
				Success bool           `json:"success"`
				Data    map[string]any `json:"data"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
			assert.True(t, env.Success)
			assert.Equal(t, "https://cdn.example.com/avatars/user-42.jpg?X-Amz-Expires=3600&sig=fresh", env.Data["avatar_url"])
			assert.Equal(t, "Sara M", env.Data["display_name"])
			assert.Equal(t, "sara", env.Data["username"])
			assert.Equal(t, float64(12), env.Data["follower_count"])
			assert.Equal(t, float64(7), env.Data["following_count"])
			assert.Equal(t, float64(33), env.Data["liked_count"])
			assert.Equal(t, float64(5), env.Data["playlist_count"])
			ct := env.Data["current_track"].(map[string]any)
			assert.Equal(t, "track-9", ct["id"])
			assert.Equal(t, "https://cdn.example.com/catalog-covers/track-9.jpg?X-Amz-Expires=3600&sig=fresh", ct["cover_url"])

			userObj := env.Data["user"].(map[string]any)
			assert.Equal(t, "https://cdn.example.com/avatars/user-42.jpg?X-Amz-Expires=3600&sig=fresh", userObj["avatar_url"])
			assert.Equal(t, "https://cdn.example.com/avatars/user-42.jpg?X-Amz-Expires=3600&sig=fresh", userObj["avatarUrl"])
		})
	}

	t.Run("/api/v1/users/:id/profile", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/users/"+repo.user.ID+"/profile", nil)
		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code)
		var env struct {
			Success bool           `json:"success"`
			Data    map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
		assert.Equal(t, "Sara M", env.Data["display_name"])
		assert.Equal(t, "Sara M", env.Data["full_name"])
		assert.Equal(t, "https://cdn.example.com/avatars/user-42.jpg?X-Amz-Expires=3600&sig=fresh", env.Data["avatar_url"])
		assert.Equal(t, float64(12), env.Data["follower_count"])
		assert.Equal(t, float64(5), env.Data["playlist_count"])
		ct := env.Data["current_track"].(map[string]any)
		assert.Equal(t, "track-9", ct["id"])
	})
}
