package home

import (
	"bytes"
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// mockRepoForPlayback implements RepositoryInterface for service-level tests.
type mockRepoForPlayback struct {
	mu              sync.Mutex
	events          map[string]ListeningEvent
	recentTracks    map[string]map[string]time.Time
	err             error
	batchLookupMock func(ctx context.Context, ids []string) ([]LookupResult, error)
}

func newMockRepoForPlayback() *mockRepoForPlayback {
	return &mockRepoForPlayback{
		events:       make(map[string]ListeningEvent),
		recentTracks: make(map[string]map[string]time.Time),
	}
}

func (m *mockRepoForPlayback) Discoverable(ctx context.Context, limit, offset int) ([]TrackCard, error) {
	return nil, nil
}
func (m *mockRepoForPlayback) PlayableBy(ctx context.Context, userID string, limit, offset int) ([]TrackCard, error) {
	return nil, nil
}
func (m *mockRepoForPlayback) BatchLookup(ctx context.Context, ids []string) ([]LookupResult, error) {
	results := make([]LookupResult, 0, len(ids))
	for _, id := range ids {
		results = append(results, LookupResult{ID: id, Status: "ok", Card: &TrackCard{ID: id, Title: "Track " + id[:8], Playable: true}})
	}
	if m.batchLookupMock != nil {
		return m.batchLookupMock(ctx, ids)
	}
	return results, nil
}
func (m *mockRepoForPlayback) NewReleases(ctx context.Context, limit int, cursorPublishedAt *time.Time, cursorID string, windowDays *int) ([]TrackCard, bool, error) {
	return nil, false, nil
}
func (m *mockRepoForPlayback) Popular(ctx context.Context, limit int) ([]TrackCard, error) {
	return nil, nil
}
func (m *mockRepoForPlayback) CreateFeatured(ctx context.Context, ft FeaturedTrack) (FeaturedTrack, error) {
	return FeaturedTrack{}, nil
}
func (m *mockRepoForPlayback) ListFeaturedAdmin(ctx context.Context, limit, offset int, statusFilter, liveFilter, expiredFilter string) ([]FeaturedTrack, int, error) {
	return nil, 0, nil
}
func (m *mockRepoForPlayback) GetFeaturedByID(ctx context.Context, id string) (FeaturedTrack, error) {
	return FeaturedTrack{}, sql.ErrNoRows
}
func (m *mockRepoForPlayback) UpdateFeatured(ctx context.Context, id string, updates map[string]any) (FeaturedTrack, error) {
	return FeaturedTrack{}, nil
}
func (m *mockRepoForPlayback) DeleteFeatured(ctx context.Context, id string) (bool, error) {
	return false, nil
}
func (m *mockRepoForPlayback) ListLiveFeaturedForPublic(ctx context.Context, limit int, cursorKey string) ([]FeaturedTrack, bool, string, error) {
	return nil, false, "", nil
}
func (m *mockRepoForPlayback) NextBoundary(ctx context.Context) (time.Time, error) {
	return time.Time{}, nil
}
func (m *mockRepoForPlayback) CountLiveFeatured(ctx context.Context) (int, error) {
	return 0, nil
}
func (m *mockRepoForPlayback) InsertListeningEvent(ctx context.Context, le ListeningEvent) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return "", false, m.err
	}
	key := le.PlaySessionID + "|" + le.EventType
	if _, exists := m.events[key]; exists {
		return m.events[key].ID, false, nil
	}
	// Set OccurredAt to now since the DB would set it via DEFAULT
	if le.OccurredAt == nil {
		now := time.Now()
		le.OccurredAt = &now
	}
	m.events[key] = le
	return le.ID, true, nil
}
func (m *mockRepoForPlayback) UpsertUserRecentTrack(ctx context.Context, userID, trackID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	if m.recentTracks[userID] == nil {
		m.recentTracks[userID] = make(map[string]time.Time)
	}
	m.recentTracks[userID][trackID] = time.Now()
	return nil
}
func (m *mockRepoForPlayback) GetUserRecentTracks(ctx context.Context, userID string, limit int, cursorLastPlayedAt *time.Time, cursorTrackID string) ([]TrackCard, bool, string, error) {
	return nil, false, "", nil
}
func (m *mockRepoForPlayback) GetStartedEvent(ctx context.Context, playSessionID string) (*ListeningEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := playSessionID + "|playback_started"
	le, exists := m.events[key]
	if !exists {
		return nil, sql.ErrNoRows
	}
	return &le, nil
}

var _ RepositoryInterface = (*mockRepoForPlayback)(nil)

// ---- model.go tests ----

func TestEventTypeConstants(t *testing.T) {
	assert.Equal(t, "playback_started", EventTypePlaybackStarted)
	assert.Equal(t, "qualified_play", EventTypeQualifiedPlay)
	assert.True(t, ValidEventType(EventTypePlaybackStarted))
	assert.True(t, ValidEventType(EventTypeQualifiedPlay))
	assert.False(t, ValidEventType("invalid_event"))
}

func TestPlaybackEventConfigDefaults(t *testing.T) {
	cfg := DefaultPlaybackEventConfig()
	assert.Equal(t, 30, cfg.QualifiedPlayThresholdSeconds)
	assert.Equal(t, 2, cfg.QualifiedPlayToleranceSeconds)
	assert.Equal(t, 50, cfg.QualifiedPlayMinDurationPercent)
	assert.Equal(t, 60, cfg.ShortTrackThresholdSeconds)
	assert.Equal(t, 60, cfg.RateLimitEventsPerMinute)
	assert.Equal(t, 90, cfg.ListeningEventsRetentionDays)
}

// ---- service tests ----

func TestService_RecordPlaybackEvent_StartedSuccess(t *testing.T) {
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	trackID := uuid.NewString()
	resp, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
		PlaySessionID: uuid.NewString(),
		TrackID:       trackID,
		EventType:     EventTypePlaybackStarted,
	})
	require.NoError(t, err)
	assert.Equal(t, "accepted", resp.Status)
	assert.NotEmpty(t, resp.EventID)
}

func TestService_RecordPlaybackEvent_StartedIdempotent(t *testing.T) {
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	playSessionID := uuid.NewString()
	trackID := uuid.NewString()

	// First request
	resp1, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
		PlaySessionID: playSessionID,
		TrackID:       trackID,
		EventType:     EventTypePlaybackStarted,
	})
	require.NoError(t, err)
	assert.Equal(t, "accepted", resp1.Status)

	// Duplicate request (same session + event type)
	resp2, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
		PlaySessionID: playSessionID,
		TrackID:       trackID,
		EventType:     EventTypePlaybackStarted,
	})
	require.NoError(t, err)
	assert.Equal(t, "accepted", resp2.Status) // still 200, not an error
}

func TestService_RecordPlaybackEvent_ConcurrentStarted(t *testing.T) {
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	playSessionID := uuid.NewString()
	trackID := uuid.NewString()

	var wg sync.WaitGroup
	errors := make([]error, 50)
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
				PlaySessionID: playSessionID,
				TrackID:       trackID,
				EventType:     EventTypePlaybackStarted,
			})
			errors[i] = err
		}(i)
	}
	wg.Wait()

	// All should succeed (no errors)
	for i, err := range errors {
		assert.NoError(t, err, "concurrent request %d failed", i)
	}

	repo.mu.Lock()
	count := 0
	for key := range repo.events {
		if key == playSessionID+"|playback_started" {
			count++
		}
	}
	repo.mu.Unlock()
	assert.Equal(t, 1, count, "should have exactly 1 row for 50 concurrent identical started events")
}

func TestService_RecordPlaybackEvent_QualifiedBeforeStarted(t *testing.T) {
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	playSessionID := uuid.NewString()
	trackID := uuid.NewString()

	// Qualified play without prior started
	resp, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
		PlaySessionID: playSessionID,
		TrackID:       trackID,
		EventType:     EventTypeQualifiedPlay,
		ListenedMs:    ptrInt(30000),
	})
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusConflict, appErr.StatusCode)
	assert.Equal(t, "rejected", resp.Status)
}

func TestService_RecordPlaybackEvent_QualifiedTooEarly(t *testing.T) {
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	playSessionID := uuid.NewString()
	trackID := uuid.NewString()

	// First, record playback_started
	_, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
		PlaySessionID: playSessionID,
		TrackID:       trackID,
		EventType:     EventTypePlaybackStarted,
	})
	require.NoError(t, err)

	// Then qualified play at 5s (threshold is 30s, tolerance 2s)
	resp, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
		PlaySessionID: playSessionID,
		TrackID:       trackID,
		EventType:     EventTypeQualifiedPlay,
		ListenedMs:    ptrInt(5000),
	})
	require.Error(t, err)
	assert.Equal(t, "rejected", resp.Status)
}

func TestService_RecordPlaybackEvent_QualifiedDifferentActor(t *testing.T) {
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	playSessionID := uuid.NewString()
	trackID := uuid.NewString()

	// User A starts playback
	_, err := svc.RecordPlaybackEvent(context.Background(), "user-a", nil, PlaybackEventRequest{
		PlaySessionID: playSessionID,
		TrackID:       trackID,
		EventType:     EventTypePlaybackStarted,
	})
	require.NoError(t, err)

	// User B tries to complete with qualified play
	resp, err := svc.RecordPlaybackEvent(context.Background(), "user-b", nil, PlaybackEventRequest{
		PlaySessionID: playSessionID,
		TrackID:       trackID,
		EventType:     EventTypeQualifiedPlay,
		ListenedMs:    ptrInt(35000),
	})
	require.Error(t, err)
	assert.Equal(t, "rejected", resp.Status)
}

func TestService_RecordPlaybackEvent_QualifiedSuccess(t *testing.T) {
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	playSessionID := uuid.NewString()
	trackID := uuid.NewString()

	// User starts playback
	_, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
		PlaySessionID: playSessionID,
		TrackID:       trackID,
		EventType:     EventTypePlaybackStarted,
	})
	require.NoError(t, err)

	// Reduce threshold for testing so we don't need to wait 30 seconds
	svc.playbackCfg.QualifiedPlayThresholdSeconds = 1
	svc.playbackCfg.QualifiedPlayToleranceSeconds = 0

	// Wait slightly to ensure elapsed > threshold - tolerance
	time.Sleep(2 * time.Second)

	// Qualified play after threshold should succeed
	resp, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
		PlaySessionID: playSessionID,
		TrackID:       trackID,
		EventType:     EventTypeQualifiedPlay,
		ListenedMs:    ptrInt(35000),
	})
	require.NoError(t, err)
	assert.Equal(t, "accepted", resp.Status)
}

func TestService_RecordPlaybackEvent_ShortTrack(t *testing.T) {
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	playSessionID := uuid.NewString()
	trackID := uuid.NewString()

	// User starts playback with a short track (30s duration)
	_, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
		PlaySessionID: playSessionID,
		TrackID:       trackID,
		EventType:     EventTypePlaybackStarted,
		ListenedMs:    ptrInt(30000), // 30s track
	})
	require.NoError(t, err)

	// Wait for ~15s (50% of 30s)
	time.Sleep(16 * time.Second)

	// Qualified play at 15s (50% of 30s) should succeed for short tracks
	resp, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
		PlaySessionID: playSessionID,
		TrackID:       trackID,
		EventType:     EventTypeQualifiedPlay,
		ListenedMs:    ptrInt(15000),
	})
	require.NoError(t, err)
	assert.Equal(t, "accepted", resp.Status)
}

func TestService_RecordPlaybackEvent_NonPlayableTrack(t *testing.T) {
	repo := newMockRepoForPlayback()
	// Override BatchLookup to return not discoverable
	repo.batchLookupMock = func(ctx context.Context, ids []string) ([]LookupResult, error) {
		t.Logf("batchLookupMock CALLED with ids: %v", ids)
		return []LookupResult{{ID: ids[0], Status: "unavailable"}}, nil
	}

	t.Logf("batchLookupMock is nil: %v", repo.batchLookupMock == nil)
	results, _ := repo.BatchLookup(context.Background(), []string{"test-track"})
	t.Logf("Direct BatchLookup returned: %+v", results)

	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	resp, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
		PlaySessionID: uuid.NewString(),
		TrackID:       uuid.NewString(),
		EventType:     EventTypePlaybackStarted,
	})
	// Non-playable track should return rejected status
	assert.Equal(t, "rejected", resp.Status)
	if err != nil {
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, apperrors.CodeNotFound, appErr.Code)
	}
}

func TestService_RecordPlaybackEvent_GuestWithoutAnonymousID(t *testing.T) {
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	resp, err := svc.RecordPlaybackEvent(context.Background(), "", nil, PlaybackEventRequest{
		PlaySessionID: uuid.NewString(),
		TrackID:       uuid.NewString(),
		EventType:     EventTypePlaybackStarted,
	})
	require.Error(t, err)
	assert.Equal(t, "rejected", resp.Status)
}

func TestService_RecordPlaybackEvent_BothUserAndAnonymous(t *testing.T) {
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	// User ID takes precedence over anonymous_id
	anonID := uuid.NewString()
	resp, err := svc.RecordPlaybackEvent(context.Background(), "user-1", &anonID, PlaybackEventRequest{
		PlaySessionID: uuid.NewString(),
		TrackID:       uuid.NewString(),
		EventType:     EventTypePlaybackStarted,
	})
	require.NoError(t, err)
	assert.Equal(t, "accepted", resp.Status)
}

func TestService_RecordPlaybackEvent_InvalidEventType(t *testing.T) {
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	resp, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
		PlaySessionID: uuid.NewString(),
		TrackID:       uuid.NewString(),
		EventType:     "invalid_event",
	})
	require.Error(t, err)
	assert.Equal(t, "rejected", resp.Status)
}

func TestService_RecordPlaybackEvent_RateLimit(t *testing.T) {
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 2, nil, zap.NewNop()) // liveCap=2, rate limiter default 60/min

	// Exhaust rate limiter by making 60 requests quickly
	trackID := uuid.NewString()
	for i := 0; i < DefaultPlaybackEventConfig().RateLimitEventsPerMinute; i++ {
		_, err := svc.RecordPlaybackEvent(context.Background(), "user-ratelimit", nil, PlaybackEventRequest{
			PlaySessionID: uuid.NewString(),
			TrackID:       trackID,
			EventType:     EventTypePlaybackStarted,
		})
		require.NoError(t, err)
	}

	// Next request should be rate limited
	resp, err := svc.RecordPlaybackEvent(context.Background(), "user-ratelimit", nil, PlaybackEventRequest{
		PlaySessionID: uuid.NewString(),
		TrackID:       trackID,
		EventType:     EventTypePlaybackStarted,
	})
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusTooManyRequests, appErr.StatusCode)
	assert.Equal(t, "rejected", resp.Status)
}

func TestService_RecordPlaybackEvent_RateLimitDifferentUser(t *testing.T) {
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	trackID := uuid.NewString()

	// Exhaust rate limiter for user-1
	for i := 0; i < DefaultPlaybackEventConfig().RateLimitEventsPerMinute; i++ {
		_, err := svc.RecordPlaybackEvent(context.Background(), "user-1", nil, PlaybackEventRequest{
			PlaySessionID: uuid.NewString(),
			TrackID:       trackID,
			EventType:     EventTypePlaybackStarted,
		})
		require.NoError(t, err)
	}

	// User-2 should still be able to make requests
	resp, err := svc.RecordPlaybackEvent(context.Background(), "user-2", nil, PlaybackEventRequest{
		PlaySessionID: uuid.NewString(),
		TrackID:       trackID,
		EventType:     EventTypePlaybackStarted,
	})
	require.NoError(t, err)
	assert.Equal(t, "accepted", resp.Status)
}

// ---- helper ----

func ptrInt(v int) *int {
	return &v
}

func TestHandler_PlaybackEvents_GuestWithoutListenedMs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newMockRepoForPlayback()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())
	h := NewHandler(svc, validator.New())

	r := gin.New()
	r.POST("/events", h.PlaybackEventsHandler)

	body := `{"play_session_id":"` + uuid.NewString() + `","track_id":"` + uuid.NewString() + `","event_type":"playback_started","anonymous_id":"anon-123"}`
	req := httptest.NewRequest(http.MethodPost, "/events", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}
