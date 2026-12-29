package home

import (
    "context"
    "database/sql"
    "fmt"
    "regexp"
    "strings"
    "sync"
    "testing"
    "time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// setupMockRepoFT creates a sqlmock database and repository.
func setupMockRepoFT(t *testing.T) (*sqlx.DB, sqlmock.Sqlmock, *Repository) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	sqlxDB := sqlx.NewDb(db, "pgx")
	t.Cleanup(func() { _ = db.Close() })
	return sqlxDB, mock, NewRepository(sqlxDB)
}

// mockRepo implements RepositoryInterface for service-level tests.
type mockRepoFT struct {
	mu              sync.Mutex
	featured        map[string]FeaturedTrack
	liveCount       int
	err             error
	batchLookupMock func(ctx context.Context, ids []string) ([]LookupResult, error)
}

func newMockRepoFT() *mockRepoFT {
	return &mockRepoFT{featured: make(map[string]FeaturedTrack)}
}

func (m *mockRepoFT) Discoverable(ctx context.Context, limit, offset int) ([]TrackCard, error) {
	return nil, nil
}
func (m *mockRepoFT) PlayableBy(ctx context.Context, userID string, limit, offset int) ([]TrackCard, error) {
	return nil, nil
}
func (m *mockRepoFT) BatchLookup(ctx context.Context, ids []string) ([]LookupResult, error) {
    fmt.Printf("BATCHLOOKUP: batchLookupMock nil=%v\n", m.batchLookupMock == nil)
    if m.batchLookupMock != nil {
        return m.batchLookupMock(ctx, ids)
    }
	results := make([]LookupResult, 0, len(ids))
	for _, id := range ids {
		results = append(results, LookupResult{ID: id, Status: "ok", Card: &TrackCard{ID: id, Title: "Track " + id[:8], Playable: true}})
	}
	return results, nil
}
func (m *mockRepoFT) NewReleases(ctx context.Context, limit int, cursorPublishedAt *time.Time, cursorID string, windowDays *int) ([]TrackCard, bool, error) {
	return nil, false, nil
}
func (m *mockRepoFT) Popular(ctx context.Context, limit int) ([]TrackCard, error) {
	results := make([]TrackCard, 0, limit)
	for i := 0; i < limit; i++ {
		results = append(results, TrackCard{
			ID:       fmt.Sprintf("track-%d", i),
			Title:    "Popular Track " + fmt.Sprintf("%d", i),
			Playable: true,
		})
	}
	return results, nil
}
func (m *mockRepoFT) CreateFeatured(ctx context.Context, ft FeaturedTrack) (FeaturedTrack, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return FeaturedTrack{}, m.err
	}
	m.featured[ft.ID] = ft
	if ft.Status == FeaturedStatusPublished {
		m.liveCount++
	}
	return ft, nil
}
func (m *mockRepoFT) ListFeaturedAdmin(ctx context.Context, limit, offset int, statusFilter, liveFilter, expiredFilter string) ([]FeaturedTrack, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, 0, m.err
	}
	var items []FeaturedTrack
	now := time.Now()
	for _, ft := range m.featured {
		if statusFilter != "" && ft.Status != statusFilter {
			continue
		}
		if liveFilter == "true" && (ft.Status != FeaturedStatusPublished || ft.StartAt == nil || ft.EndAt == nil || !ft.StartAt.Before(now) || !ft.EndAt.After(now)) {
			continue
		}
		if expiredFilter == "true" && ft.EndAt != nil && !ft.EndAt.After(now) {
			continue
		}
		items = append(items, ft)
	}
	return items, len(items), nil
}
func (m *mockRepoFT) GetFeaturedByID(ctx context.Context, id string) (FeaturedTrack, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ft, ok := m.featured[id]
	if !ok {
		return FeaturedTrack{}, sql.ErrNoRows
	}
	return ft, nil
}
func (m *mockRepoFT) UpdateFeatured(ctx context.Context, id string, updates map[string]any) (FeaturedTrack, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ft, ok := m.featured[id]
	if !ok {
		return FeaturedTrack{}, sql.ErrNoRows
	}
	if v, ok := updates["status"].(string); ok {
		ft.Status = v
	}
	if v, ok := updates["priority"].(float64); ok {
		ft.Priority = int(v)
	}
	if v, ok := updates["title"].(string); ok {
		ft.Title = &v
	}
	if v, ok := updates["description"].(string); ok {
		ft.Description = &v
	}
	if v, ok := updates["start_at"].(time.Time); ok {
		ft.StartAt = &v
	}
	if v, ok := updates["end_at"].(time.Time); ok {
		ft.EndAt = &v
	}
	ft.UpdatedAt = time.Now()
	m.featured[id] = ft
	return ft, nil
}
func (m *mockRepoFT) DeleteFeatured(ctx context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.featured[id]; !ok {
		return false, nil
	}
	delete(m.featured, id)
	return true, nil
}
func (m *mockRepoFT) ListLiveFeaturedForPublic(ctx context.Context, limit int, cursorKey string) ([]FeaturedTrack, bool, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, false, "", m.err
	}
	now := time.Now()
	var items []FeaturedTrack
	for _, ft := range m.featured {
		if ft.Status != FeaturedStatusPublished || ft.DeletedAt != nil {
			continue
		}
		if ft.StartAt == nil || ft.EndAt == nil {
			continue
		}
		if !ft.StartAt.Before(now) || !ft.EndAt.After(now) {
			continue
		}
		items = append(items, ft)
	}
	return items, false, "", nil
}
func (m *mockRepoFT) NextBoundary(ctx context.Context) (time.Time, error) {
	return time.Time{}, nil
}
func (m *mockRepoFT) CountLiveFeatured(ctx context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.liveCount, nil
}
func (m *mockRepoFT) GetStartedEvent(ctx context.Context, playSessionID string) (*ListeningEvent, error) {
	return nil, sql.ErrNoRows
}
func (m *mockRepoFT) GetUserRecentTracks(ctx context.Context, userID string, limit int, cursorLastPlayedAt *time.Time, cursorTrackID string) ([]TrackCard, bool, string, error) {
	return nil, false, "", nil
}
func (m *mockRepoFT) InsertListeningEvent(ctx context.Context, le ListeningEvent) (string, bool, error) {
	return uuid.NewString(), true, nil
}
func (m *mockRepoFT) UpsertUserRecentTrack(ctx context.Context, userID, trackID string) error {
	return nil
}

// compile-time check
var _ RepositoryInterface = (*mockRepoFT)(nil)

// ---- model.go tests ----

func TestLivePredSQL(t *testing.T) {
	assert.Contains(t, LivePredSQL, "status = 'published'")
	assert.Contains(t, LivePredSQL, "start_at <= NOW()")
	assert.Contains(t, LivePredSQL, "end_at > NOW()")
	assert.Contains(t, LivePredSQL, "deleted_at IS NULL")
}

func TestNextBoundary(t *testing.T) {
	now := time.Now()
	past := now.Add(-time.Hour)
	future1 := now.Add(time.Hour)
	future2 := now.Add(2 * time.Hour)

	items := []FeaturedTrack{
		{ID: "1", Status: FeaturedStatusPublished, StartAt: &past, EndAt: &future1},
		{ID: "2", Status: FeaturedStatusPublished, StartAt: &future2, EndAt: &future2},
		{ID: "3", Status: FeaturedStatusDraft, StartAt: &future1, EndAt: &future2},
		{ID: "4", Status: FeaturedStatusPublished, StartAt: &future1, EndAt: &future1, DeletedAt: &now},
	}

	boundary := NextBoundary(now, items)
	assert.Equal(t, future1, boundary)
}

func TestNextBoundaryEmpty(t *testing.T) {
	now := time.Now()
	boundary := NextBoundary(now, nil)
	assert.True(t, boundary.IsZero())
}

func TestRuneCount(t *testing.T) {
	assert.Equal(t, 3, runeCount("abc"))
	assert.Equal(t, 4, runeCount("سلام"))    // 4 Persian runes: س، ل، ا، م
	assert.Equal(t, 7, runeCount("abcسلام")) // 3 + 4
}

func TestFeaturedStatusConstants(t *testing.T) {
	assert.Equal(t, "draft", FeaturedStatusDraft)
	assert.Equal(t, "published", FeaturedStatusPublished)
	assert.Equal(t, "disabled", FeaturedStatusDisabled)
}

func TestFeaturedLimits(t *testing.T) {
	assert.Equal(t, 120, FeaturedTitleMaxRunes)
	assert.Equal(t, 400, FeaturedDescMaxRunes)
	assert.Equal(t, 0, FeaturedPriorityMin)
	assert.Equal(t, 1000, FeaturedPriorityMax)
	assert.Equal(t, 5, FeaturedDefaultLimit)
	assert.Equal(t, 10, FeaturedMaxLimit)
	assert.Equal(t, 20, FeaturedLiveCapDefault)
}

// ---- repository tests (sqlmock) ----

func TestRepository_CreateFeatured(t *testing.T) {
	_, mock, repo := setupMockRepoFT(t)

	ft := FeaturedTrack{
		ID:        uuid.NewString(),
		TrackID:   uuid.NewString(),
		Title:     strPtrFT("Test Track"),
		Priority:  10,
		Status:    FeaturedStatusPublished,
		StartAt:   timePtrFT(time.Now().Add(-time.Minute)),
		EndAt:     timePtrFT(time.Now().Add(time.Hour)),
		CreatedBy: strPtrFT("user-1"),
		UpdatedBy: strPtrFT("user-1"),
	}

	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO featured_tracks`)).
		WithArgs(ft.ID, ft.TrackID, ft.Title, ft.Description, ft.Priority, ft.Status, *ft.StartAt, *ft.EndAt, ft.CreatedBy, ft.UpdatedBy).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "track_id", "title", "description", "priority", "status",
			"start_at", "end_at", "created_by", "updated_by", "created_at", "updated_at", "deleted_at",
		}).AddRow(
			ft.ID, ft.TrackID, ft.Title, ft.Description, ft.Priority, ft.Status,
			*ft.StartAt, *ft.EndAt, ft.CreatedBy, ft.UpdatedBy,
			time.Now(), time.Now(), nil,
		))

	created, err := repo.CreateFeatured(context.Background(), ft)
	require.NoError(t, err)
	assert.Equal(t, ft.ID, created.ID)
	assert.Equal(t, ft.TrackID, created.TrackID)
}

func TestRepository_GetFeaturedByID(t *testing.T) {
	_, mock, repo := setupMockRepoFT(t)

	id := uuid.NewString()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id, track_id, title, description, priority, status, start_at, end_at, created_by, updated_by, created_at, updated_at, deleted_at FROM featured_tracks WHERE id`)).
		WithArgs(id).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "track_id", "title", "description", "priority", "status",
			"start_at", "end_at", "created_by", "updated_by", "created_at", "updated_at", "deleted_at",
		}).AddRow(
			id, uuid.NewString(), strPtrFT("Test"), nil, 5, FeaturedStatusPublished,
			timePtrFT(time.Now().Add(-time.Minute)), timePtrFT(time.Now().Add(time.Hour)),
			strPtrFT("user-1"), strPtrFT("user-1"),
			time.Now(), time.Now(), nil,
		))

	ft, err := repo.GetFeaturedByID(context.Background(), id)
	require.NoError(t, err)
	assert.Equal(t, id, ft.ID)
}

func TestRepository_GetFeaturedByIDNotFound(t *testing.T) {
	_, mock, repo := setupMockRepoFT(t)

	id := uuid.NewString()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id, track_id, title, description, priority, status, start_at, end_at, created_by, updated_by, created_at, updated_at, deleted_at FROM featured_tracks WHERE id`)).
		WithArgs(id).
		WillReturnError(sql.ErrNoRows)

	_, err := repo.GetFeaturedByID(context.Background(), id)
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

func TestRepository_DeleteFeatured(t *testing.T) {
	_, mock, repo := setupMockRepoFT(t)

	id := uuid.NewString()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE featured_tracks SET deleted_at = NOW(), updated_at = NOW() WHERE id`)).
		WithArgs(id).
		WillReturnResult(sqlmock.NewResult(1, 1))

	deleted, err := repo.DeleteFeatured(context.Background(), id)
	require.NoError(t, err)
	assert.True(t, deleted)
}

func TestRepository_ListLiveFeaturedForPublic(t *testing.T) {
	_, mock, repo := setupMockRepoFT(t)

	now := time.Now()
	trackID := uuid.NewString()
	mock.ExpectQuery(regexp.QuoteMeta(`INNER JOIN tracks t ON t.id = ft.track_id`)).
		WithArgs(6). // fetchLimit = 5+1
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "track_id", "title", "description", "priority", "status",
			"start_at", "end_at", "created_by", "updated_by", "created_at", "updated_at", "deleted_at",
		}).AddRow(
			uuid.NewString(), trackID, strPtrFT("Track"), nil, 1, FeaturedStatusPublished,
			timePtrFT(now.Add(-time.Minute)), timePtrFT(now.Add(time.Hour)),
			strPtrFT("user-1"), strPtrFT("user-1"),
			time.Now(), time.Now(), nil,
		))

	items, hasMore, nextCursor, err := repo.ListLiveFeaturedForPublic(context.Background(), 5, "")
	require.NoError(t, err)
	assert.False(t, hasMore)
	assert.Empty(t, nextCursor)
	assert.Len(t, items, 1)
	assert.Equal(t, trackID, items[0].TrackID)
}

func TestRepository_CountLiveFeatured(t *testing.T) {
	_, mock, repo := setupMockRepoFT(t)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COUNT(*) FROM featured_tracks WHERE status = 'published' AND deleted_at IS NULL AND start_at <= NOW() AND end_at > NOW()`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))

	count, err := repo.CountLiveFeatured(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 3, count)
}

// ---- service tests ----

func TestService_CreateFeatured_Success(t *testing.T) {
	repo := newMockRepoFT()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	trackID := uuid.NewString()
	startAt := time.Now().Add(-time.Minute)
	endAt := time.Now().Add(time.Hour)

	resp, err := svc.CreateFeatured(context.Background(), "user-1", CreateFeaturedRequest{
		TrackID:  trackID,
		Priority: 10,
		Status:   FeaturedStatusPublished,
		StartAt:  startAt.Format(time.RFC3339),
		EndAt:    endAt.Format(time.RFC3339),
	})
	require.NoError(t, err)
	assert.NotNil(t, resp)
	assert.NotEmpty(t, resp.FeaturedID)
	assert.Equal(t, 10, resp.Priority)
}

func TestService_CreateFeatured_NotDiscoverable(t *testing.T) {
	repo := newMockRepoFT()
	// Override BatchLookup to return not discoverable
	repo.batchLookupMock = func(ctx context.Context, ids []string) ([]LookupResult, error) {
		return []LookupResult{{ID: ids[0], Status: "unavailable"}}, nil
	}

	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	_, err := svc.CreateFeatured(context.Background(), "user-1", CreateFeaturedRequest{
		TrackID:  uuid.NewString(),
		Priority: 10,
		Status:   FeaturedStatusPublished,
		StartAt:  time.Now().Add(-time.Minute).Format(time.RFC3339),
		EndAt:    time.Now().Add(time.Hour).Format(time.RFC3339),
	})
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, apperrors.CodeBadRequest, appErr.Code)
}

func TestService_CreateFeatured_InvalidRunes(t *testing.T) {
	repo := newMockRepoFT()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	// Title with 121 runes
	longTitle := strings.Repeat("a", 121)
	_, err := svc.CreateFeatured(context.Background(), "user-1", CreateFeaturedRequest{
		TrackID:  uuid.NewString(),
		Title:    &longTitle,
		Priority: 10,
		Status:   FeaturedStatusPublished,
		StartAt:  time.Now().Add(-time.Minute).Format(time.RFC3339),
		EndAt:    time.Now().Add(time.Hour).Format(time.RFC3339),
	})
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, apperrors.CodeBadRequest, appErr.Code)
}

func TestService_CreateFeatured_PersianTitle(t *testing.T) {
	repo := newMockRepoFT()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	persianTitle := "موسیقی ایرانی"
	_, err := svc.CreateFeatured(context.Background(), "user-1", CreateFeaturedRequest{
		TrackID:  uuid.NewString(),
		Title:    &persianTitle,
		Priority: 10,
		Status:   FeaturedStatusPublished,
		StartAt:  time.Now().Add(-time.Minute).Format(time.RFC3339),
		EndAt:    time.Now().Add(time.Hour).Format(time.RFC3339),
	})
	require.NoError(t, err)
}

func TestService_CreateFeatured_LiveCap(t *testing.T) {
	repo := newMockRepoFT()
	repo.liveCount = 20 // at cap
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	_, err := svc.CreateFeatured(context.Background(), "user-1", CreateFeaturedRequest{
		TrackID:  uuid.NewString(),
		Priority: 10,
		Status:   FeaturedStatusPublished,
		StartAt:  time.Now().Add(-time.Minute).Format(time.RFC3339),
		EndAt:    time.Now().Add(time.Hour).Format(time.RFC3339),
	})
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, apperrors.CodeBadRequest, appErr.Code)
	assert.Contains(t, appErr.Message, "live featured cap")
}

func TestService_UpdateFeatured_ReflectsImmediately(t *testing.T) {
	repo := newMockRepoFT()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	// Create a featured track first
	ft, err := repo.CreateFeatured(context.Background(), FeaturedTrack{
		ID:        "featured-1",
		TrackID:   uuid.NewString(),
		Priority:  5,
		Status:    FeaturedStatusPublished,
		StartAt:   timePtrFT(time.Now().Add(-time.Minute)),
		EndAt:     timePtrFT(time.Now().Add(time.Hour)),
		CreatedBy: strPtrFT("user-1"),
		UpdatedBy: strPtrFT("user-1"),
	})
	require.NoError(t, err)
	assert.Equal(t, 5, ft.Priority)

	// Update priority
	resp, err := svc.UpdateFeatured(context.Background(), "featured-1", "user-1", map[string]any{
		"priority": 100.0,
	})
	require.NoError(t, err)
	assert.Equal(t, 100, resp.Priority)

	// Verify it's reflected in repo
	ft2, err := repo.GetFeaturedByID(context.Background(), "featured-1")
	require.NoError(t, err)
	assert.Equal(t, 100, ft2.Priority)
}

func TestService_DeleteFeatured(t *testing.T) {
	repo := newMockRepoFT()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	// Create first
	_, err := repo.CreateFeatured(context.Background(), FeaturedTrack{
		ID:        "featured-del",
		TrackID:   uuid.NewString(),
		Priority:  5,
		Status:    FeaturedStatusPublished,
		StartAt:   timePtrFT(time.Now().Add(-time.Minute)),
		EndAt:     timePtrFT(time.Now().Add(time.Hour)),
		CreatedBy: strPtrFT("user-1"),
		UpdatedBy: strPtrFT("user-1"),
	})
	require.NoError(t, err)

	// Delete
	err = svc.DeleteFeatured(context.Background(), "featured-del", "user-1")
	require.NoError(t, err)

	// Verify deleted
	_, err = repo.GetFeaturedByID(context.Background(), "featured-del")
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

func TestService_ListLiveFeaturedForPublic_SkipsUnplayable(t *testing.T) {
	repo := newMockRepoFT()
	// Make track unavailable
	repo.batchLookupMock = func(ctx context.Context, ids []string) ([]LookupResult, error) {
		return []LookupResult{{ID: ids[0], Status: "unavailable"}}, nil
	}

	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	// Add a live featured track
	_, err := repo.CreateFeatured(context.Background(), FeaturedTrack{
		ID:        "featured-1",
		TrackID:   uuid.NewString(),
		Priority:  1,
		Status:    FeaturedStatusPublished,
		StartAt:   timePtrFT(time.Now().Add(-time.Minute)),
		EndAt:     timePtrFT(time.Now().Add(time.Hour)),
		CreatedBy: strPtrFT("user-1"),
		UpdatedBy: strPtrFT("user-1"),
	})
	require.NoError(t, err)

	resp, err := svc.ListLiveFeaturedForPublic(context.Background(), 5, "")
	require.NoError(t, err)
	assert.Empty(t, resp.Items) // unplayable track skipped
}

func TestService_NextBoundary(t *testing.T) {
	repo := newMockRepoFT()
	svc := NewService(repo, 30, 20, nil, zap.NewNop())

	boundary, err := svc.NextBoundary(context.Background())
	require.NoError(t, err)
	assert.True(t, boundary.IsZero()) // mock returns zero time
}

// ---- helper functions ----

func strPtrFT(s string) *string        { return &s }
func timePtrFT(t time.Time) *time.Time { return &t }
