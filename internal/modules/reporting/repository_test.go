package reporting

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
	"github.com/mmk31585/music-backend/internal/modules/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newMockRepo(t *testing.T) (*Repository, sqlmock.Sqlmock, func()) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	sqlxDB := sqlx.NewDb(db, "postgres")
	return NewRepository(sqlxDB), mock, func() { _ = db.Close() }
}

func TestRepository_CreateReportWithTarget(t *testing.T) {
	repo, mock, cleanup := newMockRepo(t)
	defer cleanup()

	now := time.Now().UTC()
	userID := "user-1"
	reportID := "rep-1"
	field := "title"
	suggested := "Corrected Title"

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO reports")).
		WithArgs(reportID, "MUSE-ABC234", &userID, ReportTypeContent, "METADATA", nil, "wrong title", ReportStatusSubmitted, ReportPriorityNormal, nil).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "tracking_code", "user_id", "report_type", "category", "subject", "description", "status", "priority", "assigned_to", "created_at", "updated_at", "resolved_at",
		}).AddRow(reportID, "MUSE-ABC234", userID, ReportTypeContent, "METADATA", nil, "wrong title", ReportStatusSubmitted, ReportPriorityNormal, nil, now, now, nil))

	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO report_targets")).
		WithArgs("tgt-1", reportID, "track", "track-42", &field, &suggested).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "report_id", "entity_type", "entity_id", "field_name", "suggested_value", "created_at",
		}).AddRow("tgt-1", reportID, "track", "track-42", field, suggested, now))

	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO report_status_history")).
		WithArgs("hist-1", reportID, nil, ReportStatusSubmitted, &userID, nil, nil).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "report_id", "previous_status", "new_status", "changed_by", "public_note", "internal_note", "created_at",
		}).AddRow("hist-1", reportID, nil, ReportStatusSubmitted, userID, nil, nil, now))
	mock.ExpectCommit()

	rep, tgt, hist, err := repo.CreateReportWithTarget(
		context.Background(),
		Report{
			ID:           reportID,
			TrackingCode: "MUSE-ABC234",
			UserID:       &userID,
			ReportType:   ReportTypeContent,
			Category:     "METADATA",
			Description:  "wrong title",
			Status:       ReportStatusSubmitted,
			Priority:     ReportPriorityNormal,
		},
		ReportTarget{
			ID:             "tgt-1",
			ReportID:       reportID,
			EntityType:     "track",
			EntityID:       "track-42",
			FieldName:      &field,
			SuggestedValue: &suggested,
		},
		ReportStatusHistory{
			ID:        "hist-1",
			ReportID:  reportID,
			NewStatus: ReportStatusSubmitted,
			ChangedBy: &userID,
		},
	)
	require.NoError(t, err)
	assert.Equal(t, "MUSE-ABC234", rep.TrackingCode)
	assert.Equal(t, "track-42", tgt.EntityID)
	assert.Equal(t, ReportStatusSubmitted, hist.NewStatus)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_ListReports_WithFilters(t *testing.T) {
	repo, mock, cleanup := newMockRepo(t)
	defer cleanup()

	now := time.Now().UTC()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(*) FROM reports WHERE status = $1 AND report_type = $2 AND category = $3")).
		WithArgs(ReportStatusUnderReview, ReportTypeContent, "LYRICS").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	mock.ExpectQuery(regexp.QuoteMeta("FROM reports")).
		WithArgs(ReportStatusUnderReview, ReportTypeContent, "LYRICS", 20, 0).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "tracking_code", "user_id", "report_type", "category", "subject", "description", "status", "priority", "assigned_to", "created_at", "updated_at", "resolved_at",
		}).AddRow("rep-1", "MUSE-XYZ789", "user-1", ReportTypeContent, "LYRICS", "typo", "line 3 wrong", ReportStatusUnderReview, ReportPriorityNormal, nil, now, now, nil))

	items, total, err := repo.ListReports(context.Background(), ListReportsFilter{
		Status:     ReportStatusUnderReview,
		ReportType: ReportTypeContent,
		Category:   "LYRICS",
		Page:       1,
		PageSize:   20,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	require.Len(t, items, 1)
	assert.Equal(t, "MUSE-XYZ789", items[0].TrackingCode)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_UpdateReportStatusTx(t *testing.T) {
	repo, mock, cleanup := newMockRepo(t)
	defer cleanup()

	now := time.Now().UTC()
	prev := ReportStatusAccepted
	pubNote := "Fixed in catalog"
	intNote := "Edited by ops #12"
	adminID := "admin-1"

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("UPDATE reports")).
		WithArgs("rep-1", ReportStatusResolved, &now, ReportStatusAccepted).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "tracking_code", "user_id", "report_type", "category", "subject", "description", "status", "priority", "assigned_to", "created_at", "updated_at", "resolved_at",
		}).AddRow("rep-1", "MUSE-XYZ789", "user-1", ReportTypeContent, "LYRICS", nil, "typo", ReportStatusResolved, ReportPriorityNormal, nil, now, now, now))

	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO report_status_history")).
		WithArgs("hist-2", "rep-1", &prev, ReportStatusResolved, &adminID, &pubNote, &intNote).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "report_id", "previous_status", "new_status", "changed_by", "public_note", "internal_note", "created_at",
		}).AddRow("hist-2", "rep-1", prev, ReportStatusResolved, adminID, pubNote, intNote, now))
	mock.ExpectCommit()

	updated, hist, err := repo.UpdateReportStatusTx(
		context.Background(),
		"rep-1",
		ReportStatusAccepted,
		ReportStatusResolved,
		&now,
		ReportStatusHistory{
			ID:             "hist-2",
			ReportID:       "rep-1",
			PreviousStatus: &prev,
			NewStatus:      ReportStatusResolved,
			ChangedBy:      &adminID,
			PublicNote:     &pubNote,
			InternalNote:   &intNote,
		},
	)
	require.NoError(t, err)
	assert.Equal(t, ReportStatusResolved, updated.Status)
	require.NotNil(t, updated.ResolvedAt)
	require.NotNil(t, hist.InternalNote)
	assert.Equal(t, intNote, *hist.InternalNote)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_GetReportByID_NotFound(t *testing.T) {
	repo, mock, cleanup := newMockRepo(t)
	defer cleanup()

	mock.ExpectQuery(regexp.QuoteMeta("FROM reports")).
		WithArgs("missing").
		WillReturnError(sql.ErrNoRows)

	_, err := repo.GetReportByID(context.Background(), "missing")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCanTransition(t *testing.T) {
	cases := []struct {
		from string
		to   string
		ok   bool
	}{
		{ReportStatusSubmitted, ReportStatusUnderReview, true},
		{ReportStatusSubmitted, ReportStatusAccepted, true},
		{ReportStatusSubmitted, ReportStatusRejected, true},
		{ReportStatusSubmitted, ReportStatusResolved, false},
		{ReportStatusSubmitted, ReportStatusClosed, false},
		{ReportStatusUnderReview, ReportStatusNeedsMoreInfo, true},
		{ReportStatusUnderReview, ReportStatusAccepted, true},
		{ReportStatusUnderReview, ReportStatusRejected, true},
		{ReportStatusUnderReview, ReportStatusResolved, false},
		{ReportStatusNeedsMoreInfo, ReportStatusUnderReview, true},
		{ReportStatusNeedsMoreInfo, ReportStatusRejected, true},
		{ReportStatusNeedsMoreInfo, ReportStatusClosed, true},
		{ReportStatusNeedsMoreInfo, ReportStatusAccepted, false},
		{ReportStatusAccepted, ReportStatusResolved, true},
		{ReportStatusAccepted, ReportStatusClosed, true},
		{ReportStatusAccepted, ReportStatusRejected, false},
		{ReportStatusRejected, ReportStatusClosed, true},
		{ReportStatusRejected, ReportStatusAccepted, false},
		{ReportStatusResolved, ReportStatusClosed, true},
		{ReportStatusResolved, ReportStatusUnderReview, false},
		{ReportStatusClosed, ReportStatusUnderReview, false},
	}

	for _, tc := range cases {
		assert.Equal(t, tc.ok, CanTransition(tc.from, tc.to), "%s -> %s", tc.from, tc.to)
	}
}

func TestHandler_GetMyReport_OmitsInternalNote(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo, mock, cleanup := newMockRepo(t)
	defer cleanup()

	svc := NewService(repo)
	h := NewHandler(svc)

	now := time.Now().UTC()
	userID := "user-1"
	pubNote := "We are reviewing this."
	intNote := "SUPER SECRET INTERNAL NOTE"

	mock.ExpectQuery(regexp.QuoteMeta("FROM reports")).
		WithArgs("rep-1").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "tracking_code", "user_id", "report_type", "category", "subject", "description", "status", "priority", "assigned_to", "created_at", "updated_at", "resolved_at",
		}).AddRow("rep-1", "MUSE-ABC234", userID, ReportTypeContent, "AUDIO", nil, "glitch at 1:20", ReportStatusUnderReview, ReportPriorityNormal, nil, now, now, nil))

	mock.ExpectQuery(regexp.QuoteMeta("FROM report_targets")).
		WithArgs("rep-1").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "report_id", "entity_type", "entity_id", "field_name", "suggested_value", "created_at",
		}).AddRow("tgt-1", "rep-1", "track", "track-9", nil, nil, now))

	mock.ExpectQuery(regexp.QuoteMeta("FROM report_status_history")).
		WithArgs("rep-1").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "report_id", "previous_status", "new_status", "changed_by", "public_note", "internal_note", "created_at",
		}).AddRow("hist-1", "rep-1", ReportStatusSubmitted, ReportStatusUnderReview, "admin-1", pubNote, intNote, now))

	r := gin.New()
	r.GET("/api/v1/me/reports/:id", func(c *gin.Context) {
		c.Set(auth.UserIDContextKey, userID)
		h.GetMyReport(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/reports/rep-1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), "internal_note")
	assert.NotContains(t, w.Body.String(), intNote)
	assert.Contains(t, w.Body.String(), pubNote)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestHandler_CreateContentReport_GeneratesTrackingCode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo, mock, cleanup := newMockRepo(t)
	defer cleanup()

	svc := NewService(repo)
	h := NewHandler(svc)

	now := time.Now().UTC()
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO reports")).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), ReportTypeContent, "AUDIO", nil, "audio cuts off", ReportStatusSubmitted, ReportPriorityNormal, nil).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "tracking_code", "user_id", "report_type", "category", "subject", "description", "status", "priority", "assigned_to", "created_at", "updated_at", "resolved_at",
		}).AddRow("rep-1", "MUSE-ABC234", "user-1", ReportTypeContent, "AUDIO", nil, "audio cuts off", ReportStatusSubmitted, ReportPriorityNormal, nil, now, now, nil))
	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO report_targets")).
		WithArgs(sqlmock.AnyArg(), "rep-1", "track", "trk-1", nil, nil).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "report_id", "entity_type", "entity_id", "field_name", "suggested_value", "created_at",
		}).AddRow("tgt-1", "rep-1", "track", "trk-1", nil, nil, now))
	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO report_status_history")).
		WithArgs(sqlmock.AnyArg(), "rep-1", nil, ReportStatusSubmitted, sqlmock.AnyArg(), nil, nil).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "report_id", "previous_status", "new_status", "changed_by", "public_note", "internal_note", "created_at",
		}).AddRow("hist-1", "rep-1", nil, ReportStatusSubmitted, "user-1", nil, nil, now))
	mock.ExpectCommit()

	r := gin.New()
	r.POST("/api/v1/reports/content", func(c *gin.Context) {
		c.Set(auth.UserIDContextKey, "user-1")
		h.CreateContentReport(c)
	})

	body := `{"entity_type":"track","entity_id":"trk-1","category":"audio","description":"audio cuts off"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/reports/content", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusCreated, w.Code)
	var resp struct {
		Success bool               `json:"success"`
		Data    PublicReportDetail `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.True(t, strings.HasPrefix(resp.Data.TrackingCode, "MUSE-"))

	code, err := generateTrackingCode()
	require.NoError(t, err)
	assert.Regexp(t, `^MUSE-[A-Z2-9]{6}$`, code)
	require.NoError(t, mock.ExpectationsWereMet())
}
