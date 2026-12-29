package analytics

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupService(t *testing.T, enabled bool, sampleRate float64) (*Service, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	sqlxDB := sqlx.NewDb(db, "pgx")
	t.Cleanup(func() { _ = db.Close() })
	repo := NewRepository(sqlxDB)
	return &Service{repo: repo, enabled: enabled, sampleRate: sampleRate}, mock
}

func homeEvent(eventName string, trackID string) HomeAnalyticsEvent {
	e := HomeAnalyticsEvent{EventName: eventName}
	if trackID != "" {
		e.TrackID = trackID
	}
	return e
}

// expectHomeInserts sets up mock expectations for n home-event INSERTs
// in a single transaction (BeginTx once, Exec n times, Commit once).
func expectHomeInserts(t *testing.T, mock sqlmock.Sqlmock, n int) {
	t.Helper()
	result := sqlmock.NewResult(1, int64(n))
	// Single transaction: Begin once, Exec n times, Commit once.
	mock.ExpectBegin()
	for i := 0; i < n; i++ {
		// Match the INSERT into analytics_events (multi-line SQL).
		mock.ExpectExec(regexp.QuoteMeta("INSERT INTO analytics_events")).
			WillReturnResult(result)
	}
	mock.ExpectCommit()
}

func TestTrackHomeEvents_Allowlist(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()

	svc, mock := setupService(t, true, 1.0)

	valid := []HomeAnalyticsEvent{
		homeEvent(string(EventHomeViewed), ""),
		homeEvent(string(EventHomeSectionViewed), ""),
		homeEvent(string(EventTrackClicked), uuid.New().String()),
		homeEvent(string(EventSectionViewAll), ""),
		homeEvent(string(EventFeaturedTrackClicked), uuid.New().String()),
		homeEvent(string(EventHistoryTrackClicked), uuid.New().String()),
	}

	expectHomeInserts(t, mock, len(valid))
	a, r := svc.TrackHomeEvents(ctx, &userID, valid)
	assert.Equal(t, len(valid), a)
	assert.Equal(t, 0, r)
	require.NoError(t, mock.ExpectationsWereMet())

	invalid := []HomeAnalyticsEvent{
		{EventName: "home_not_a_real_event"},
		{EventName: "track_played"},
		{EventName: ""},
		{EventName: "home_viewed "},
	}

	// Invalid events are rejected before hitting the DB — no mock calls.
	for _, e := range invalid {
		a, r := svc.TrackHomeEvents(ctx, &userID, []HomeAnalyticsEvent{e})
		assert.Equal(t, 0, a, "event %s should be rejected", e.EventName)
		assert.Equal(t, 1, r)
	}
}

func TestTrackHomeEvents_Sampling(t *testing.T) {
	ctx := context.Background()

	// Sample rate 0 -> nothing accepted (sampling drops everything, not rejection)
	svc0, _ := setupService(t, true, 0.0)
	a0, r0 := svc0.TrackHomeEvents(ctx, nil, []HomeAnalyticsEvent{homeEvent(string(EventHomeViewed), "")})
	assert.Equal(t, 0, a0)
	assert.Equal(t, 0, r0)

	// Sample rate 1 -> all accepted (DB insert expected)
	svc1, mock1 := setupService(t, true, 1.0)
	expectHomeInserts(t, mock1, 1)
	a1, r1 := svc1.TrackHomeEvents(ctx, nil, []HomeAnalyticsEvent{homeEvent(string(EventHomeViewed), "")})
	assert.Equal(t, 1, a1)
	assert.Equal(t, 0, r1)
	require.NoError(t, mock1.ExpectationsWereMet())
}

func TestTrackHomeEvents_KillSwitch(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()

	svc, mock := setupService(t, false, 1.0)

	// Kill switch: no DB calls at all.
	a, r := svc.TrackHomeEvents(ctx, &userID, []HomeAnalyticsEvent{homeEvent(string(EventHomeViewed), "")})
	assert.Equal(t, 0, a)
	assert.Equal(t, 0, r)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTrackHomeEvents_BatchLimit(t *testing.T) {
	ctx := context.Background()

	svc, mock := setupService(t, true, 1.0)

	// Handler enforces MaxHomeEventsBatch limit (20), so service receives
	// at most this many events. Test that service processes the max allowed
	// batch successfully.
	events := make([]HomeAnalyticsEvent, MaxHomeEventsBatch)
	for i := range events {
		events[i] = homeEvent(string(EventHomeViewed), "")
	}

	expectHomeInserts(t, mock, MaxHomeEventsBatch)
	a, r := svc.TrackHomeEvents(ctx, nil, events)
	// All events within the batch limit should be accepted.
	assert.Equal(t, MaxHomeEventsBatch, a)
	assert.Equal(t, 0, r)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTrackHomeEvents_AnonymousID(t *testing.T) {
	ctx := context.Background()
	anonID := uuid.New().String()

	svc, mock := setupService(t, true, 1.0)

	// No anonymous ID — NULL anonymous_id column.
	expectHomeInserts(t, mock, 1)
	a, r := svc.TrackHomeEvents(ctx, nil, []HomeAnalyticsEvent{homeEvent(string(EventHomeViewed), "")})
	assert.Equal(t, 1, a)
	assert.Equal(t, 0, r)

	// With anonymous ID.
	expectHomeInserts(t, mock, 1)
	a2, r2 := svc.TrackHomeEvents(ctx, nil, []HomeAnalyticsEvent{
		{EventName: string(EventHomeViewed), AnonymousID: anonID},
	})
	assert.Equal(t, 1, a2)
	assert.Equal(t, 0, r2)

	require.NoError(t, mock.ExpectationsWereMet())
}
