package auth

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubServiceRepo struct {
	mockUserRepo
	findSessionAny      func(ctx context.Context, rt string) (AuthSession, error)
	findSessionByID     func(ctx context.Context, id string) (AuthSession, error)
	rotateSession       func(ctx context.Context, sessionID, newRT string, ua, ip *string, exp time.Time) (string, bool, error)
	revokeFamily        func(ctx context.Context, familyID, reason string) ([]string, error)
	revokeAll           func(ctx context.Context, userID, reason string) ([]string, error)
	revokeSession       func(ctx context.Context, sessionID, reason string) (bool, error)
	revokeByRT          func(ctx context.Context, rt string) (string, error)
	countActiveSessions func(ctx context.Context, userID string) (int, error)
	listSessions        func(ctx context.Context, userID string) ([]AuthSession, error)
	updateUser          func(ctx context.Context, id string, updates map[string]any) error
	countUsersByRole    func(ctx context.Context, role string) (int, error)
}

func (s *stubServiceRepo) FindSessionByRefreshTokenAny(ctx context.Context, rt string) (AuthSession, error) {
	if s.findSessionAny != nil {
		return s.findSessionAny(ctx, rt)
	}
	return s.mockUserRepo.FindSessionByRefreshTokenAny(ctx, rt)
}

func (s *stubServiceRepo) FindSessionByID(ctx context.Context, id string) (AuthSession, error) {
	if s.findSessionByID != nil {
		return s.findSessionByID(ctx, id)
	}
	return s.mockUserRepo.FindSessionByID(ctx, id)
}

func (s *stubServiceRepo) RotateSession(ctx context.Context, sessionID, newRT string, ua, ip *string, exp time.Time) (string, bool, error) {
	if s.rotateSession != nil {
		return s.rotateSession(ctx, sessionID, newRT, ua, ip, exp)
	}
	return s.mockUserRepo.RotateSession(ctx, sessionID, newRT, ua, ip, exp)
}

func (s *stubServiceRepo) RevokeTokenFamily(ctx context.Context, familyID, reason string) ([]string, error) {
	if s.revokeFamily != nil {
		return s.revokeFamily(ctx, familyID, reason)
	}
	return nil, nil
}

func (s *stubServiceRepo) RevokeAllSessionsForUser(ctx context.Context, userID, reason string) ([]string, error) {
	if s.revokeAll != nil {
		return s.revokeAll(ctx, userID, reason)
	}
	return nil, nil
}

func (s *stubServiceRepo) RevokeSession(ctx context.Context, sessionID, reason string) (bool, error) {
	if s.revokeSession != nil {
		return s.revokeSession(ctx, sessionID, reason)
	}
	return true, nil
}

func (s *stubServiceRepo) RevokeSessionByRefreshToken(ctx context.Context, rt string) (string, error) {
	if s.revokeByRT != nil {
		return s.revokeByRT(ctx, rt)
	}
	return "", nil
}

func (s *stubServiceRepo) CountActiveSessions(ctx context.Context, userID string) (int, error) {
	if s.countActiveSessions != nil {
		return s.countActiveSessions(ctx, userID)
	}
	return 1, nil
}

func (s *stubServiceRepo) ListSessionsForUser(ctx context.Context, userID string) ([]AuthSession, error) {
	if s.listSessions != nil {
		return s.listSessions(ctx, userID)
	}
	return nil, nil
}

func (s *stubServiceRepo) UpdateUser(ctx context.Context, id string, updates map[string]any) error {
	if s.updateUser != nil {
		return s.updateUser(ctx, id, updates)
	}
	return nil
}

func (s *stubServiceRepo) CountUsersByRole(ctx context.Context, role string) (int, error) {
	if s.countUsersByRole != nil {
		return s.countUsersByRole(ctx, role)
	}
	return 2, nil
}

func newRedisTokenManager(t *testing.T) (*TokenManager, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return newTestTokenManager().WithRedis(rdb), mr
}

func TestService_Refresh_GraceWindowReturnsPersistedSuccessorToken(t *testing.T) {
	t.Parallel()

	tm, _ := newRedisTokenManager(t)
	user := User{ID: "u-1", Username: "alice", Role: UserRoleListener, IsActive: true, Status: UserStatusActive}
	oldRT, _, err := tm.GenerateRefreshToken(user)
	require.NoError(t, err)

	now := time.Now()
	familyID := "fam-1"
	successorID := "sess-2"
	var cachedSuccessorRT string
	rotatedOnce := false
	familyRevoked := false

	repo := &stubServiceRepo{
		mockUserRepo: mockUserRepo{
			findUser: func(_ context.Context, id string) (User, error) { return user, nil },
		},
		findSessionAny: func(_ context.Context, _ string) (AuthSession, error) {
			return AuthSession{
				ID:            "sess-1",
				UserID:        user.ID,
				ExpiresAt:     now.Add(time.Hour),
				TokenFamilyID: &familyID,
			}, nil
		},
		rotateSession: func(_ context.Context, _ string, newRT string, _, _ *string, _ time.Time) (string, bool, error) {
			if !rotatedOnce {
				rotatedOnce = true
				cachedSuccessorRT = newRT
				return successorID, true, nil
			}
			return "", false, nil
		},
		findSessionByID: func(_ context.Context, id string) (AuthSession, error) {
			if id == "sess-1" {
				revokedAt := time.Now()
				return AuthSession{
					ID:            "sess-1",
					UserID:        user.ID,
					ExpiresAt:     now.Add(time.Hour),
					RevokedAt:     &revokedAt,
					ReplacedBy:    &successorID,
					TokenFamilyID: &familyID,
				}, nil
			}
			return AuthSession{
				ID:            successorID,
				UserID:        user.ID,
				ExpiresAt:     now.Add(time.Hour),
				TokenFamilyID: &familyID,
			}, nil
		},
		revokeFamily: func(_ context.Context, _, _ string) ([]string, error) {
			familyRevoked = true
			return []string{"sess-1"}, nil
		},
	}

	svc := NewServiceWithConfig(repo, tm, nil, 5, 10)
	ctx := context.Background()

	// Tab A wins rotation.
	res1, err := svc.Refresh(ctx, RefreshRequest{RefreshToken: oldRT}, "ua", "127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, cachedSuccessorRT, res1.RefreshToken)
	assert.NotEmpty(t, res1.AccessToken)

	// Tab B races with oldRT within the 10s grace window.
	res2, err := svc.Refresh(ctx, RefreshRequest{RefreshToken: oldRT}, "ua", "127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, cachedSuccessorRT, res2.RefreshToken)
	assert.NotEmpty(t, res2.AccessToken)
	assert.False(t, familyRevoked)
}

func TestService_Refresh_BeyondGraceRevokesTokenFamilyAndMarksRedis(t *testing.T) {
	t.Parallel()

	tm, _ := newRedisTokenManager(t)
	user := User{ID: "u-1", Username: "alice", Role: UserRoleListener, IsActive: true, Status: UserStatusActive}
	oldRT, _, err := tm.GenerateRefreshToken(user)
	require.NoError(t, err)

	revokedAt := time.Now().Add(-2 * time.Minute)
	familyID := "fam-compromised"
	successorID := "sess-2"
	var revokedFamily string

	repo := &stubServiceRepo{
		mockUserRepo: mockUserRepo{
			findUser: func(_ context.Context, _ string) (User, error) { return user, nil },
		},
		findSessionAny: func(_ context.Context, _ string) (AuthSession, error) {
			return AuthSession{
				ID:            "sess-1",
				UserID:        user.ID,
				ExpiresAt:     time.Now().Add(time.Hour),
				RevokedAt:     &revokedAt,
				ReplacedBy:    &successorID,
				TokenFamilyID: &familyID,
			}, nil
		},
		findSessionByID: func(_ context.Context, id string) (AuthSession, error) {
			return AuthSession{
				ID:            id,
				UserID:        user.ID,
				ExpiresAt:     time.Now().Add(time.Hour),
				RevokedAt:     &revokedAt,
				ReplacedBy:    &successorID,
				TokenFamilyID: &familyID,
			}, nil
		},
		rotateSession: func(_ context.Context, _, _ string, _, _ *string, _ time.Time) (string, bool, error) {
			return "", false, nil
		},
		revokeFamily: func(_ context.Context, fid, _ string) ([]string, error) {
			revokedFamily = fid
			return []string{"sess-2", "sess-3"}, nil
		},
	}

	svc := NewServiceWithConfig(repo, tm, nil, 5, 10)
	ctx := context.Background()
	_, err = svc.Refresh(ctx, RefreshRequest{RefreshToken: oldRT}, "ua", "127.0.0.1")
	require.Error(t, err)

	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusUnauthorized, appErr.StatusCode)
	assert.Equal(t, familyID, revokedFamily)

	// All revoked family sessions must be marked in Redis immediately.
	for _, sid := range []string{"sess-1", "sess-2", "sess-3"} {
		rev, rerr := tm.IsSessionRevoked(ctx, sid)
		require.NoError(t, rerr)
		assert.True(t, rev, "session %s should be marked revoked in Redis", sid)
	}
}

func TestService_Refresh_ExpiredSessionReturns401WithoutFamilyRevocation(t *testing.T) {
	t.Parallel()

	tm := newTestTokenManager()
	user := User{ID: "u-1", Username: "alice", Role: UserRoleListener, IsActive: true, Status: UserStatusActive}
	rt, _, err := tm.GenerateRefreshToken(user)
	require.NoError(t, err)

	familyID := "fam-exp"
	familyRevoked := false
	repo := &stubServiceRepo{
		mockUserRepo: mockUserRepo{
			findUser: func(_ context.Context, _ string) (User, error) { return user, nil },
		},
		findSessionAny: func(_ context.Context, _ string) (AuthSession, error) {
			return AuthSession{
				ID:            "sess-exp",
				UserID:        user.ID,
				ExpiresAt:     time.Now().Add(-5 * time.Minute),
				TokenFamilyID: &familyID,
			}, nil
		},
		revokeFamily: func(_ context.Context, _, _ string) ([]string, error) {
			familyRevoked = true
			return nil, nil
		},
	}

	svc := NewServiceWithConfig(repo, tm, nil, 5, 10)
	_, err = svc.Refresh(context.Background(), RefreshRequest{RefreshToken: rt}, "ua", "127.0.0.1")
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusUnauthorized, appErr.StatusCode)
	assert.False(t, familyRevoked, "expired unrevoked session must not revoke token family")
}

func TestService_Refresh_LRUEvictionMarksRedisSessionRevoked(t *testing.T) {
	t.Parallel()

	tm, _ := newRedisTokenManager(t)
	user := User{ID: "u-1", Username: "alice", Role: UserRoleListener, IsActive: true, Status: UserStatusActive}
	rt, _, err := tm.GenerateRefreshToken(user)
	require.NoError(t, err)

	var evictedID string
	repo := &stubServiceRepo{
		mockUserRepo: mockUserRepo{
			findUser: func(_ context.Context, _ string) (User, error) { return user, nil },
		},
		findSessionAny: func(_ context.Context, _ string) (AuthSession, error) {
			return AuthSession{ID: "sess-active", UserID: user.ID, ExpiresAt: time.Now().Add(time.Hour)}, nil
		},
		countActiveSessions: func(_ context.Context, _ string) (int, error) { return 2, nil },
		listSessions: func(_ context.Context, _ string) ([]AuthSession, error) {
			return []AuthSession{{ID: "sess-newest"}, {ID: "sess-lru"}}, nil
		},
		revokeSession: func(_ context.Context, sid, _ string) (bool, error) {
			evictedID = sid
			return true, nil
		},
		rotateSession: func(_ context.Context, _, _ string, _, _ *string, _ time.Time) (string, bool, error) {
			return "sess-rotated", true, nil
		},
	}

	svc := NewServiceWithConfig(repo, tm, nil, 2, 10)
	ctx := context.Background()
	_, err = svc.Refresh(ctx, RefreshRequest{RefreshToken: rt}, "ua", "127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, "sess-lru", evictedID)

	revoked, rerr := tm.IsSessionRevoked(ctx, "sess-lru")
	require.NoError(t, rerr)
	assert.True(t, revoked)
}

func TestService_Refresh_RejectsSuspendedUser(t *testing.T) {
	t.Parallel()

	tm := newTestTokenManager()
	user := User{ID: "u-1", Username: "alice", Role: UserRoleListener, IsActive: true, Status: UserStatusSuspended}
	rt, _, err := tm.GenerateRefreshToken(user)
	require.NoError(t, err)

	repo := &stubServiceRepo{
		mockUserRepo: mockUserRepo{
			findUser: func(_ context.Context, _ string) (User, error) { return user, nil },
		},
		findSessionAny: func(_ context.Context, _ string) (AuthSession, error) {
			return AuthSession{ID: "sess-1", UserID: user.ID, ExpiresAt: time.Now().Add(time.Hour)}, nil
		},
	}

	svc := NewServiceWithConfig(repo, tm, nil, 5, 10)
	_, err = svc.Refresh(context.Background(), RefreshRequest{RefreshToken: rt}, "ua", "127.0.0.1")
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusForbidden, appErr.StatusCode)
	assert.Equal(t, string(CodeAccountSuspended), appErr.Code)
}

func TestService_Logout_PropagatesRedisSessionAndBlocksAccessTokenOnlyOnSuccess(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	user := User{ID: "u-1", Role: UserRoleListener}

	t.Run("success marks session revoked and blocklists access token", func(t *testing.T) {
		t.Parallel()
		tm, _ := newRedisTokenManager(t)
		at, _, err := tm.GenerateAccessToken(user, "sess-logout")
		require.NoError(t, err)
		claims, err := tm.ParseAccessToken(at)
		require.NoError(t, err)

		repo := &stubServiceRepo{
			revokeByRT: func(_ context.Context, _ string) (string, error) {
				return "sess-logout", nil
			},
		}
		svc := NewService(repo, tm)
		require.NoError(t, svc.Logout(ctx, LogoutRequest{RefreshToken: "rt-1", AccessToken: at}))

		revoked, err := tm.IsSessionRevoked(ctx, "sess-logout")
		require.NoError(t, err)
		assert.True(t, revoked)

		blocked, err := tm.IsBlocked(ctx, claims.ID)
		require.NoError(t, err)
		assert.True(t, blocked)
	})

	t.Run("db error does not blocklist access token", func(t *testing.T) {
		t.Parallel()
		tm, _ := newRedisTokenManager(t)
		at, _, err := tm.GenerateAccessToken(user, "sess-fail")
		require.NoError(t, err)
		claims, err := tm.ParseAccessToken(at)
		require.NoError(t, err)

		repo := &stubServiceRepo{
			revokeByRT: func(_ context.Context, _ string) (string, error) {
				return "", errors.New("db unreachable")
			},
		}
		svc := NewService(repo, tm)
		err = svc.Logout(ctx, LogoutRequest{RefreshToken: "rt-1", AccessToken: at})
		require.Error(t, err)

		blocked, berr := tm.IsBlocked(ctx, claims.ID)
		require.NoError(t, berr)
		assert.False(t, blocked, "access token must not be blocklisted if DB revocation failed")
	})
}

func TestService_SessionRevocationPropagatesToRedis(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("DeleteSession marks Redis", func(t *testing.T) {
		t.Parallel()
		tm, _ := newRedisTokenManager(t)
		repo := &stubServiceRepo{
			revokeSession: func(_ context.Context, sid, _ string) (bool, error) { return true, nil },
		}
		svc := NewService(repo, tm)
		require.NoError(t, svc.DeleteSession(ctx, "sess-del"))

		revoked, err := tm.IsSessionRevoked(ctx, "sess-del")
		require.NoError(t, err)
		assert.True(t, revoked)
	})

	t.Run("DeleteAllSessions includeCurrent=false skips current session", func(t *testing.T) {
		t.Parallel()
		tm, _ := newRedisTokenManager(t)
		repo := &stubServiceRepo{
			listSessions: func(_ context.Context, _ string) ([]AuthSession, error) {
				return []AuthSession{{ID: "sess-cur"}, {ID: "sess-other-1"}, {ID: "sess-other-2"}}, nil
			},
			revokeSession: func(_ context.Context, sid, _ string) (bool, error) { return true, nil },
		}
		svc := NewService(repo, tm)
		n, err := svc.DeleteAllSessions(ctx, "u-1", "sess-cur", false)
		require.NoError(t, err)
		assert.Equal(t, int64(2), n)

		revCur, _ := tm.IsSessionRevoked(ctx, "sess-cur")
		rev1, _ := tm.IsSessionRevoked(ctx, "sess-other-1")
		rev2, _ := tm.IsSessionRevoked(ctx, "sess-other-2")
		assert.False(t, revCur)
		assert.True(t, rev1)
		assert.True(t, rev2)
	})

	t.Run("DeleteAllSessions includeCurrent=true revokes all including current", func(t *testing.T) {
		t.Parallel()
		tm, _ := newRedisTokenManager(t)
		repo := &stubServiceRepo{
			listSessions: func(_ context.Context, _ string) ([]AuthSession, error) {
				return []AuthSession{{ID: "sess-cur"}, {ID: "sess-other-1"}}, nil
			},
			revokeSession: func(_ context.Context, sid, _ string) (bool, error) { return true, nil },
		}
		svc := NewService(repo, tm)
		n, err := svc.DeleteAllSessions(ctx, "u-1", "sess-cur", true)
		require.NoError(t, err)
		assert.Equal(t, int64(2), n)

		revCur, _ := tm.IsSessionRevoked(ctx, "sess-cur")
		rev1, _ := tm.IsSessionRevoked(ctx, "sess-other-1")
		assert.True(t, revCur)
		assert.True(t, rev1)
	})

	t.Run("AdminRevokeAllSessionsForUser marks all returned IDs", func(t *testing.T) {
		t.Parallel()
		tm, _ := newRedisTokenManager(t)
		repo := &stubServiceRepo{
			revokeAll: func(_ context.Context, _, _ string) ([]string, error) {
				return []string{"sess-a", "sess-b"}, nil
			},
		}
		svc := NewService(repo, tm)
		n, err := svc.AdminRevokeAllSessionsForUser(ctx, "u-1", "abuse")
		require.NoError(t, err)
		assert.Equal(t, int64(2), n)

		revA, _ := tm.IsSessionRevoked(ctx, "sess-a")
		revB, _ := tm.IsSessionRevoked(ctx, "sess-b")
		assert.True(t, revA)
		assert.True(t, revB)
	})
}

func TestService_AdminUpdateUser_SyncsStatusAndEnforcesGuards(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("disabling user syncs status=disabled and revokes Redis sessions", func(t *testing.T) {
		t.Parallel()
		tm, _ := newRedisTokenManager(t)
		var captured map[string]any
		user := User{ID: "u-target", Role: UserRoleListener, IsActive: true, Status: UserStatusActive}
		repo := &stubServiceRepo{
			mockUserRepo: mockUserRepo{
				findUser: func(_ context.Context, _ string) (User, error) { return user, nil },
			},
			updateUser: func(_ context.Context, _ string, updates map[string]any) error {
				captured = updates
				user.IsActive = false
				user.Status = UserStatusDisabled
				return nil
			},
			revokeAll: func(_ context.Context, _, _ string) ([]string, error) {
				return []string{"sess-disabled-1"}, nil
			},
		}

		svc := NewService(repo, tm)
		inactive := false
		item, err := svc.AdminUpdateUser(ctx, "u-admin", "u-target", AdminUpdateUserRequest{IsActive: &inactive})
		require.NoError(t, err)
		assert.False(t, item.IsActive)
		assert.Equal(t, false, captured["is_active"])
		assert.Equal(t, UserStatusDisabled, captured["status"])

		revoked, rerr := tm.IsSessionRevoked(ctx, "sess-disabled-1")
		require.NoError(t, rerr)
		assert.True(t, revoked)
	})

	t.Run("reactivating user syncs status=active", func(t *testing.T) {
		t.Parallel()
		var captured map[string]any
		user := User{ID: "u-target", Role: UserRoleListener, IsActive: false, Status: UserStatusDisabled}
		repo := &stubServiceRepo{
			mockUserRepo: mockUserRepo{
				findUser: func(_ context.Context, _ string) (User, error) { return user, nil },
			},
			updateUser: func(_ context.Context, _ string, updates map[string]any) error {
				captured = updates
				user.IsActive = true
				user.Status = UserStatusActive
				return nil
			},
		}
		svc := NewService(repo, newTestTokenManager())
		active := true
		_, err := svc.AdminUpdateUser(ctx, "u-admin", "u-target", AdminUpdateUserRequest{IsActive: &active})
		require.NoError(t, err)
		assert.Equal(t, true, captured["is_active"])
		assert.Equal(t, UserStatusActive, captured["status"])
	})

	t.Run("self-modification blocked with 403", func(t *testing.T) {
		t.Parallel()
		svc := NewService(&stubServiceRepo{}, newTestTokenManager())
		role := UserRoleListener
		_, err := svc.AdminUpdateUser(ctx, "u-admin", "u-admin", AdminUpdateUserRequest{Role: &role})
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusForbidden, appErr.StatusCode)
	})

	t.Run("invalid role blocked with 400", func(t *testing.T) {
		t.Parallel()
		repo := &stubServiceRepo{
			mockUserRepo: mockUserRepo{
				findUser: func(_ context.Context, id string) (User, error) {
					return User{ID: id, Role: UserRoleListener, IsActive: true, Status: UserStatusActive}, nil
				},
			},
		}
		svc := NewService(repo, newTestTokenManager())
		badRole := "super_hacker"
		_, err := svc.AdminUpdateUser(ctx, "u-admin", "u-target", AdminUpdateUserRequest{Role: &badRole})
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusBadRequest, appErr.StatusCode)
	})

	t.Run("last admin demotion and disable blocked with 403", func(t *testing.T) {
		t.Parallel()
		repo := &stubServiceRepo{
			mockUserRepo: mockUserRepo{
				findUser: func(_ context.Context, id string) (User, error) {
					return User{ID: id, Role: UserRoleAdmin, IsActive: true, Status: UserStatusActive}, nil
				},
			},
			countUsersByRole: func(_ context.Context, _ string) (int, error) { return 1, nil },
		}
		svc := NewService(repo, newTestTokenManager())

		role := UserRoleListener
		_, err := svc.AdminUpdateUser(ctx, "u-other-admin", "u-last-admin", AdminUpdateUserRequest{Role: &role})
		require.Error(t, err)
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusForbidden, appErr.StatusCode)

		inactive := false
		_, err = svc.AdminUpdateUser(ctx, "u-other-admin", "u-last-admin", AdminUpdateUserRequest{IsActive: &inactive})
		require.Error(t, err)
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, http.StatusForbidden, appErr.StatusCode)
	})
}
