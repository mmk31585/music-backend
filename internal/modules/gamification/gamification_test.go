package gamification

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/mmk31585/music-backend/internal/platform/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupGamificationTestDB(t *testing.T) (*Repository, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return NewRepository(sqlx.NewDb(db, "sqlmock")), mock
}

func TestCalculateLevel(t *testing.T) {
	lvl, title, _, next := CalculateLevel(0)
	assert.Equal(t, 1, lvl)
	assert.Equal(t, "Novice Listener", title)
	assert.Equal(t, int64(100), next)

	lvl, _, _, next = CalculateLevel(100)
	assert.Equal(t, 2, lvl)
	assert.Equal(t, int64(520), next)

	lvl, title, _, next = CalculateLevel(500000)
	assert.Equal(t, 20, lvl)
	assert.Equal(t, "Persian Gem", title)
	assert.Equal(t, int64(500000), next)
}

func TestDailyXPCapForSource(t *testing.T) {
	assert.Equal(t, 60, DailyXPCapForSource("stream"))
	assert.Equal(t, 30, DailyXPCapForSource("like"))
	assert.Equal(t, 20, DailyXPCapForSource("share"))
	assert.Equal(t, 0, DailyXPCapForSource("admin"))
}

func TestCanonicalChallengeSource(t *testing.T) {
	assert.Equal(t, "challenge_stream", CanonicalChallengeSource("streams"))
	assert.Equal(t, "challenge_like", CanonicalChallengeSource("likes"))
	assert.Equal(t, "challenge_share", CanonicalChallengeSource("shares"))
	assert.Equal(t, "upload", CanonicalChallengeSource("upload"))
	assert.Equal(t, "contribution", CanonicalChallengeSource("contribute"))
	assert.Equal(t, "review", CanonicalChallengeSource("review"))
	assert.Equal(t, "upload_published", CanonicalChallengeSource("publish"))
	assert.Equal(t, "streak", CanonicalChallengeSource("login"))
}

func TestCalculateStreakBonus(t *testing.T) {
	assert.Equal(t, 0, CalculateStreakBonus(0))
	assert.Equal(t, 0, CalculateStreakBonus(1))
	assert.Equal(t, 5, CalculateStreakBonus(2))
	assert.Equal(t, 30, CalculateStreakBonus(7))
	assert.Equal(t, 35, CalculateStreakBonus(10))
}

func TestDefaultMissionTemplates(t *testing.T) {
	tpls := DefaultMissionTemplates()
	require.NotEmpty(t, tpls)
	daily, weekly := 0, 0
	for _, tpl := range tpls {
		assert.NotEmpty(t, tpl.Title)
		assert.Greater(t, tpl.TargetCount, 0)
		assert.Greater(t, tpl.XPReward, 0)
		if tpl.Window == "daily" {
			daily++
		} else if tpl.Window == "weekly" {
			weekly++
		}
	}
	assert.GreaterOrEqual(t, daily, 3)
	assert.GreaterOrEqual(t, weekly, 2)
}

func TestAddXPLedger_IdempotentDuplicate(t *testing.T) {
	repo, mock := setupGamificationTestDB(t)
	userID := uuid.NewString()
	key := "like:" + userID + ":" + uuid.NewString()

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT COALESCE\\(SUM\\(amount\\), 0\\) FROM xp_transactions WHERE user_id = \\$1").
		WithArgs(userID).
		WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(42))
	mock.ExpectQuery("SELECT EXISTS\\(SELECT 1 FROM xp_transactions WHERE idempotency_key = \\$1\\)").
		WithArgs(key).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectRollback()

	bal, awarded, err := repo.AddXPLedger(context.Background(), userID, XPForLike, "like", &key, DefaultRuleVersion, nil)
	require.NoError(t, err)
	assert.False(t, awarded)
	assert.Equal(t, int64(42), bal)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAddXPLedger_DailyCapReached(t *testing.T) {
	repo, mock := setupGamificationTestDB(t)
	userID := uuid.NewString()
	key := "stream:" + userID + ":" + uuid.NewString()

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT COALESCE\\(SUM\\(amount\\), 0\\) FROM xp_transactions WHERE user_id = \\$1").
		WithArgs(userID).
		WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(100))
	mock.ExpectQuery("SELECT EXISTS\\(SELECT 1 FROM xp_transactions WHERE idempotency_key = \\$1\\)").
		WithArgs(key).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery("SELECT COALESCE\\(SUM\\(amount\\), 0\\) FROM xp_transactions WHERE user_id = \\$1 AND source = \\$2").
		WithArgs(userID, "stream").
		WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(60))
	mock.ExpectRollback()

	bal, awarded, err := repo.AddXPLedger(context.Background(), userID, XPForStream, "stream", &key, DefaultRuleVersion, nil)
	require.NoError(t, err)
	assert.False(t, awarded)
	assert.Equal(t, int64(100), bal)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGetLeaderboard_WeeklyAndOptOutFilter(t *testing.T) {
	repo, mock := setupGamificationTestDB(t)
	userID := uuid.NewString()

	rows := sqlmock.NewRows([]string{"user_id", "username", "avatar_url", "score"}).
		AddRow(userID, "ali", "", int64(150))

	mock.ExpectQuery("WHERE xt\\.created_at >= NOW\\(\\) - INTERVAL '7 days'\\s+AND COALESCE\\(u\\.leaderboard_opt_out, FALSE\\) = FALSE").
		WithArgs(10).
		WillReturnRows(rows)

	entries, err := repo.GetLeaderboard(context.Background(), "weekly", 10, userID)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, 1, entries[0].Rank)
	assert.Equal(t, "ali", entries[0].Username)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestEventHandler_OnTrackPlayed_SkipsShortPlay(t *testing.T) {
	repo, mock := setupGamificationTestDB(t)
	svc := NewService(repo)
	eh := NewEventHandler(svc)

	ev := events.TrackPlayedEvent{
		BaseEvent: events.NewBaseEvent(),
		UserID:    uuid.New(),
		TrackID:   uuid.New(),
		Duration:  5,
		Completed: false,
	}

	err := eh.OnTrackPlayed(context.Background(), ev)
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestHandler_GetHistory_And_Preferences(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo, mock := setupGamificationTestDB(t)
	svc := NewService(repo)
	h := NewHandler(svc)

	userID := uuid.NewString()
	now := time.Now().UTC()

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("userID", userID)
		c.Next()
	})
	r.GET("/gamification/history", h.GetHistory)
	r.PATCH("/gamification/preferences", h.UpdatePreferences)

	mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM xp_transactions WHERE user_id = \\$1").
		WithArgs(userID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery("SELECT id, user_id, amount, balance_after, source").
		WithArgs(userID, 20, 0).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "amount", "balance_after", "source", "rule_version", "idempotency_key", "metadata", "created_at"}).
			AddRow(int64(1), userID, 5, 105, "like", "v1", nil, nil, now))

	req := httptest.NewRequest(http.MethodGet, "/gamification/history", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	mock.ExpectExec("UPDATE users SET leaderboard_opt_out = \\$2 WHERE id = \\$1").
		WithArgs(userID, true).
		WillReturnResult(sqlmock.NewResult(1, 1))

	prefReq := httptest.NewRequest(http.MethodPatch, "/gamification/preferences", bytes.NewBufferString(`{"leaderboard_opt_out":true}`))
	prefReq.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, prefReq)
	assert.Equal(t, http.StatusOK, w2.Code)

	require.NoError(t, mock.ExpectationsWereMet())
}
