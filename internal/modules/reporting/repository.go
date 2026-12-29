package reporting

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
)

type RepositoryInterface interface {
	CreateReportWithTarget(ctx context.Context, report Report, target ReportTarget, history ReportStatusHistory) (Report, ReportTarget, ReportStatusHistory, error)
	ListReports(ctx context.Context, filter ListReportsFilter) ([]Report, int, error)
	GetReportByID(ctx context.Context, id string) (Report, error)
	GetTargetsByReportID(ctx context.Context, reportID string) ([]ReportTarget, error)
	GetHistoryByReportID(ctx context.Context, reportID string) ([]ReportStatusHistory, error)
	UpdateReportStatusTx(ctx context.Context, reportID, expectedStatus, newStatus string, resolvedAt *time.Time, history ReportStatusHistory) (Report, ReportStatusHistory, error)
}

type Repository struct {
	db *sqlx.DB
}

func NewRepository(db *sqlx.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) CreateReportWithTarget(
	ctx context.Context,
	report Report,
	target ReportTarget,
	history ReportStatusHistory,
) (Report, ReportTarget, ReportStatusHistory, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return Report{}, ReportTarget{}, ReportStatusHistory{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var createdReport Report
	err = tx.QueryRowContext(ctx, `
		INSERT INTO reports (
			id, tracking_code, user_id, report_type, category, subject, description, status, priority, assigned_to
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id, tracking_code, user_id, report_type, category, subject, description, status, priority, assigned_to, created_at, updated_at, resolved_at
	`,
		report.ID, report.TrackingCode, report.UserID, report.ReportType, report.Category,
		report.Subject, report.Description, report.Status, report.Priority, report.AssignedTo,
	).Scan(
		&createdReport.ID, &createdReport.TrackingCode, &createdReport.UserID,
		&createdReport.ReportType, &createdReport.Category, &createdReport.Subject,
		&createdReport.Description, &createdReport.Status, &createdReport.Priority,
		&createdReport.AssignedTo, &createdReport.CreatedAt, &createdReport.UpdatedAt,
		&createdReport.ResolvedAt,
	)
	if err != nil {
		return Report{}, ReportTarget{}, ReportStatusHistory{}, err
	}

	var createdTarget ReportTarget
	err = tx.QueryRowContext(ctx, `
		INSERT INTO report_targets (
			id, report_id, entity_type, entity_id, field_name, suggested_value
		) VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, report_id, entity_type, entity_id, field_name, suggested_value, created_at
	`,
		target.ID, createdReport.ID, target.EntityType, target.EntityID, target.FieldName, target.SuggestedValue,
	).Scan(
		&createdTarget.ID, &createdTarget.ReportID, &createdTarget.EntityType,
		&createdTarget.EntityID, &createdTarget.FieldName, &createdTarget.SuggestedValue,
		&createdTarget.CreatedAt,
	)
	if err != nil {
		return Report{}, ReportTarget{}, ReportStatusHistory{}, err
	}

	var createdHistory ReportStatusHistory
	err = tx.QueryRowContext(ctx, `
		INSERT INTO report_status_history (
			id, report_id, previous_status, new_status, changed_by, public_note, internal_note
		) VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, report_id, previous_status, new_status, changed_by, public_note, internal_note, created_at
	`,
		history.ID, createdReport.ID, history.PreviousStatus, history.NewStatus,
		history.ChangedBy, history.PublicNote, history.InternalNote,
	).Scan(
		&createdHistory.ID, &createdHistory.ReportID, &createdHistory.PreviousStatus,
		&createdHistory.NewStatus, &createdHistory.ChangedBy, &createdHistory.PublicNote,
		&createdHistory.InternalNote, &createdHistory.CreatedAt,
	)
	if err != nil {
		return Report{}, ReportTarget{}, ReportStatusHistory{}, err
	}

	if err := tx.Commit(); err != nil {
		return Report{}, ReportTarget{}, ReportStatusHistory{}, err
	}
	return createdReport, createdTarget, createdHistory, nil
}

func (r *Repository) ListReports(ctx context.Context, filter ListReportsFilter) ([]Report, int, error) {
	where := make([]string, 0, 4)
	args := make([]any, 0, 6)
	argIdx := 1

	if filter.UserID != "" {
		where = append(where, fmt.Sprintf("user_id = $%d", argIdx))
		args = append(args, filter.UserID)
		argIdx++
	}
	if filter.Status != "" {
		where = append(where, fmt.Sprintf("status = $%d", argIdx))
		args = append(args, filter.Status)
		argIdx++
	}
	if filter.ReportType != "" {
		where = append(where, fmt.Sprintf("report_type = $%d", argIdx))
		args = append(args, filter.ReportType)
		argIdx++
	}
	if filter.Category != "" {
		where = append(where, fmt.Sprintf("category = $%d", argIdx))
		args = append(args, filter.Category)
		argIdx++
	}

	whereClause := ""
	if len(where) > 0 {
		whereClause = "WHERE " + strings.Join(where, " AND ")
	}

	var total int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM reports "+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	page := filter.Page
	if page < 1 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize

	query := fmt.Sprintf(`
		SELECT id, tracking_code, user_id, report_type, category, subject, description, status, priority, assigned_to, created_at, updated_at, resolved_at
		FROM reports
		%s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIdx, argIdx+1)
	args = append(args, pageSize, offset)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]Report, 0)
	for rows.Next() {
		var rep Report
		if err := rows.Scan(
			&rep.ID, &rep.TrackingCode, &rep.UserID, &rep.ReportType,
			&rep.Category, &rep.Subject, &rep.Description, &rep.Status,
			&rep.Priority, &rep.AssignedTo, &rep.CreatedAt, &rep.UpdatedAt,
			&rep.ResolvedAt,
		); err != nil {
			return nil, 0, err
		}
		items = append(items, rep)
	}
	return items, total, rows.Err()
}

func (r *Repository) GetReportByID(ctx context.Context, id string) (Report, error) {
	var rep Report
	err := r.db.QueryRowContext(ctx, `
		SELECT id, tracking_code, user_id, report_type, category, subject, description, status, priority, assigned_to, created_at, updated_at, resolved_at
		FROM reports
		WHERE id = $1
		LIMIT 1
	`, id).Scan(
		&rep.ID, &rep.TrackingCode, &rep.UserID, &rep.ReportType,
		&rep.Category, &rep.Subject, &rep.Description, &rep.Status,
		&rep.Priority, &rep.AssignedTo, &rep.CreatedAt, &rep.UpdatedAt,
		&rep.ResolvedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Report{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "report not found", nil)
		}
		return Report{}, err
	}
	return rep, nil
}

func (r *Repository) GetTargetsByReportID(ctx context.Context, reportID string) ([]ReportTarget, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, report_id, entity_type, entity_id, field_name, suggested_value, created_at
		FROM report_targets
		WHERE report_id = $1
		ORDER BY created_at ASC
	`, reportID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	targets := make([]ReportTarget, 0)
	for rows.Next() {
		var t ReportTarget
		if err := rows.Scan(
			&t.ID, &t.ReportID, &t.EntityType, &t.EntityID,
			&t.FieldName, &t.SuggestedValue, &t.CreatedAt,
		); err != nil {
			return nil, err
		}
		targets = append(targets, t)
	}
	return targets, rows.Err()
}

func (r *Repository) GetHistoryByReportID(ctx context.Context, reportID string) ([]ReportStatusHistory, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, report_id, previous_status, new_status, changed_by, public_note, internal_note, created_at
		FROM report_status_history
		WHERE report_id = $1
		ORDER BY created_at ASC
	`, reportID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	history := make([]ReportStatusHistory, 0)
	for rows.Next() {
		var h ReportStatusHistory
		if err := rows.Scan(
			&h.ID, &h.ReportID, &h.PreviousStatus, &h.NewStatus,
			&h.ChangedBy, &h.PublicNote, &h.InternalNote, &h.CreatedAt,
		); err != nil {
			return nil, err
		}
		history = append(history, h)
	}
	return history, rows.Err()
}

func (r *Repository) UpdateReportStatusTx(
	ctx context.Context,
	reportID, expectedStatus, newStatus string,
	resolvedAt *time.Time,
	history ReportStatusHistory,
) (Report, ReportStatusHistory, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return Report{}, ReportStatusHistory{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var updated Report
	err = tx.QueryRowContext(ctx, `
		UPDATE reports
		SET status = $2,
		    updated_at = NOW(),
		    resolved_at = COALESCE($3, resolved_at)
		WHERE id = $1 AND status = $4
		RETURNING id, tracking_code, user_id, report_type, category, subject, description, status, priority, assigned_to, created_at, updated_at, resolved_at
	`, reportID, newStatus, resolvedAt, expectedStatus).Scan(
		&updated.ID, &updated.TrackingCode, &updated.UserID, &updated.ReportType,
		&updated.Category, &updated.Subject, &updated.Description, &updated.Status,
		&updated.Priority, &updated.AssignedTo, &updated.CreatedAt, &updated.UpdatedAt,
		&updated.ResolvedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Report{}, ReportStatusHistory{}, apperrors.New(http.StatusConflict, "INVALID_STATUS_TRANSITION", "report status changed concurrently; please retry", nil)
		}
		return Report{}, ReportStatusHistory{}, err
	}

	var createdHistory ReportStatusHistory
	err = tx.QueryRowContext(ctx, `
		INSERT INTO report_status_history (
			id, report_id, previous_status, new_status, changed_by, public_note, internal_note
		) VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, report_id, previous_status, new_status, changed_by, public_note, internal_note, created_at
	`,
		history.ID, reportID, history.PreviousStatus, history.NewStatus,
		history.ChangedBy, history.PublicNote, history.InternalNote,
	).Scan(
		&createdHistory.ID, &createdHistory.ReportID, &createdHistory.PreviousStatus,
		&createdHistory.NewStatus, &createdHistory.ChangedBy, &createdHistory.PublicNote,
		&createdHistory.InternalNote, &createdHistory.CreatedAt,
	)
	if err != nil {
		return Report{}, ReportStatusHistory{}, err
	}

	if err := tx.Commit(); err != nil {
		return Report{}, ReportStatusHistory{}, err
	}
	return updated, createdHistory, nil
}
