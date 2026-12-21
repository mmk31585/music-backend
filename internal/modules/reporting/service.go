package reporting

import (
	"context"
	"crypto/rand"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
)

const trackingCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

type ServiceInterface interface {
	CreateContentReport(ctx context.Context, userID string, req CreateContentReportRequest) (PublicReportDetail, error)
	CreateFeedback(ctx context.Context, userID string, req CreateFeedbackRequest) (PublicReportDetail, error)
	ListUserReports(ctx context.Context, userID string, page, pageSize int) (ListReportsResponse, error)
	GetUserReport(ctx context.Context, userID, reportID string) (PublicReportDetail, error)
	AdminListReports(ctx context.Context, filter ListReportsFilter) (ListReportsResponse, error)
	AdminGetReport(ctx context.Context, reportID string) (ReportDetail, error)
	AdminUpdateStatus(ctx context.Context, adminID, reportID string, req UpdateReportStatusRequest) (ReportDetail, error)
}

type Service struct {
	repo RepositoryInterface
}

func NewService(repo RepositoryInterface) *Service {
	return &Service{repo: repo}
}

func generateTrackingCode() (string, error) {
	max := big.NewInt(int64(len(trackingCodeAlphabet)))
	b := make([]byte, 6)
	for i := range b {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b[i] = trackingCodeAlphabet[n.Int64()]
	}
	return "MUSE-" + string(b), nil
}

func (s *Service) CreateContentReport(ctx context.Context, userID string, req CreateContentReportRequest) (PublicReportDetail, error) {
	entityType := strings.TrimSpace(req.EntityType)
	entityID := strings.TrimSpace(req.EntityID)
	category := strings.TrimSpace(req.Category)
	description := strings.TrimSpace(req.Description)
	if entityType == "" || entityID == "" || category == "" || description == "" {
		return PublicReportDetail{}, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "entity_type, entity_id, category, and description are required", nil)
	}

	code, err := generateTrackingCode()
	if err != nil {
		return PublicReportDetail{}, err
	}

	reportID := uuid.NewString()
	var uid *string
	if userID != "" {
		u := userID
		uid = &u
	}

	report := Report{
		ID:           reportID,
		TrackingCode: code,
		UserID:       uid,
		ReportType:   ReportTypeContent,
		Category:     strings.ToUpper(category),
		Subject:      trimOptional(req.Subject),
		Description:  description,
		Status:       ReportStatusSubmitted,
		Priority:     ReportPriorityNormal,
	}
	target := ReportTarget{
		ID:             uuid.NewString(),
		ReportID:       reportID,
		EntityType:     strings.ToLower(entityType),
		EntityID:       entityID,
		FieldName:      trimOptional(req.FieldName),
		SuggestedValue: trimOptional(req.SuggestedValue),
	}
	history := ReportStatusHistory{
		ID:        uuid.NewString(),
		ReportID:  reportID,
		NewStatus: ReportStatusSubmitted,
		ChangedBy: uid,
	}

	createdReport, createdTarget, createdHistory, err := s.repo.CreateReportWithTarget(ctx, report, target, history)
	if err != nil {
		return PublicReportDetail{}, err
	}

	return PublicReportDetail{
		Report:  createdReport,
		Targets: []ReportTarget{createdTarget},
		History: sanitizeHistory([]ReportStatusHistory{createdHistory}),
	}, nil
}

func (s *Service) CreateFeedback(ctx context.Context, userID string, req CreateFeedbackRequest) (PublicReportDetail, error) {
	category := strings.TrimSpace(req.Category)
	description := strings.TrimSpace(req.Description)
	if category == "" || description == "" {
		return PublicReportDetail{}, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "category and description are required", nil)
	}

	area := strings.TrimSpace(req.Area)
	if area == "" {
		area = "general"
	}

	priority := strings.ToUpper(strings.TrimSpace(req.Priority))
	switch priority {
	case ReportPriorityLow, ReportPriorityNormal, ReportPriorityHigh, ReportPriorityCritical:
	default:
		priority = ReportPriorityNormal
	}

	code, err := generateTrackingCode()
	if err != nil {
		return PublicReportDetail{}, err
	}

	reportID := uuid.NewString()
	var uid *string
	if userID != "" {
		u := userID
		uid = &u
	}

	report := Report{
		ID:           reportID,
		TrackingCode: code,
		UserID:       uid,
		ReportType:   ReportTypeProductFeedback,
		Category:     strings.ToUpper(category),
		Subject:      trimOptional(req.Subject),
		Description:  description,
		Status:       ReportStatusSubmitted,
		Priority:     priority,
	}
	target := ReportTarget{
		ID:         uuid.NewString(),
		ReportID:   reportID,
		EntityType: "area",
		EntityID:   strings.ToLower(area),
	}
	history := ReportStatusHistory{
		ID:        uuid.NewString(),
		ReportID:  reportID,
		NewStatus: ReportStatusSubmitted,
		ChangedBy: uid,
	}

	createdReport, createdTarget, createdHistory, err := s.repo.CreateReportWithTarget(ctx, report, target, history)
	if err != nil {
		return PublicReportDetail{}, err
	}

	return PublicReportDetail{
		Report:  createdReport,
		Targets: []ReportTarget{createdTarget},
		History: sanitizeHistory([]ReportStatusHistory{createdHistory}),
	}, nil
}

func (s *Service) ListUserReports(ctx context.Context, userID string, page, pageSize int) (ListReportsResponse, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	items, total, err := s.repo.ListReports(ctx, ListReportsFilter{
		UserID:   userID,
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		return ListReportsResponse{}, err
	}
	return ListReportsResponse{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (s *Service) GetUserReport(ctx context.Context, userID, reportID string) (PublicReportDetail, error) {
	rep, err := s.repo.GetReportByID(ctx, reportID)
	if err != nil {
		return PublicReportDetail{}, err
	}
	if rep.UserID == nil || *rep.UserID != userID {
		return PublicReportDetail{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "report not found", nil)
	}
	targets, err := s.repo.GetTargetsByReportID(ctx, reportID)
	if err != nil {
		return PublicReportDetail{}, err
	}
	history, err := s.repo.GetHistoryByReportID(ctx, reportID)
	if err != nil {
		return PublicReportDetail{}, err
	}
	return PublicReportDetail{
		Report:  rep,
		Targets: targets,
		History: sanitizeHistory(history),
	}, nil
}

func (s *Service) AdminListReports(ctx context.Context, filter ListReportsFilter) (ListReportsResponse, error) {
	if filter.Page < 1 {
		filter.Page = 1
	}
	if filter.PageSize < 1 || filter.PageSize > 100 {
		filter.PageSize = 20
	}
	filter.Status = strings.ToUpper(strings.TrimSpace(filter.Status))
	filter.ReportType = strings.ToUpper(strings.TrimSpace(filter.ReportType))
	filter.Category = strings.ToUpper(strings.TrimSpace(filter.Category))

	items, total, err := s.repo.ListReports(ctx, filter)
	if err != nil {
		return ListReportsResponse{}, err
	}
	return ListReportsResponse{
		Items:    items,
		Total:    total,
		Page:     filter.Page,
		PageSize: filter.PageSize,
	}, nil
}

func (s *Service) AdminGetReport(ctx context.Context, reportID string) (ReportDetail, error) {
	rep, err := s.repo.GetReportByID(ctx, reportID)
	if err != nil {
		return ReportDetail{}, err
	}
	targets, err := s.repo.GetTargetsByReportID(ctx, reportID)
	if err != nil {
		return ReportDetail{}, err
	}
	history, err := s.repo.GetHistoryByReportID(ctx, reportID)
	if err != nil {
		return ReportDetail{}, err
	}
	return ReportDetail{
		Report:  rep,
		Targets: targets,
		History: history,
	}, nil
}

func (s *Service) AdminUpdateStatus(ctx context.Context, adminID, reportID string, req UpdateReportStatusRequest) (ReportDetail, error) {
	newStatus := strings.ToUpper(strings.TrimSpace(req.Status))
	rep, err := s.repo.GetReportByID(ctx, reportID)
	if err != nil {
		return ReportDetail{}, err
	}
	if !CanTransition(rep.Status, newStatus) {
		return ReportDetail{}, apperrors.New(
			http.StatusUnprocessableEntity,
			"INVALID_STATUS_TRANSITION",
			"cannot transition report from "+rep.Status+" to "+newStatus,
			nil,
		)
	}

	var resolvedAt *time.Time
	if newStatus == ReportStatusResolved {
		now := time.Now().UTC()
		resolvedAt = &now
	}

	prev := rep.Status
	var changedBy *string
	if adminID != "" {
		a := adminID
		changedBy = &a
	}

	historyEntry := ReportStatusHistory{
		ID:             uuid.NewString(),
		ReportID:       reportID,
		PreviousStatus: &prev,
		NewStatus:      newStatus,
		ChangedBy:      changedBy,
		PublicNote:     trimOptional(req.PublicNote),
		InternalNote:   trimOptional(req.InternalNote),
	}

	updated, _, err := s.repo.UpdateReportStatusTx(ctx, reportID, rep.Status, newStatus, resolvedAt, historyEntry)
	if err != nil {
		return ReportDetail{}, err
	}

	targets, err := s.repo.GetTargetsByReportID(ctx, reportID)
	if err != nil {
		return ReportDetail{}, err
	}
	history, err := s.repo.GetHistoryByReportID(ctx, reportID)
	if err != nil {
		return ReportDetail{}, err
	}

	return ReportDetail{
		Report:  updated,
		Targets: targets,
		History: history,
	}, nil
}

func sanitizeHistory(items []ReportStatusHistory) []PublicReportStatusHistory {
	out := make([]PublicReportStatusHistory, 0, len(items))
	for _, h := range items {
		out = append(out, PublicReportStatusHistory{
			ID:             h.ID,
			ReportID:       h.ReportID,
			PreviousStatus: h.PreviousStatus,
			NewStatus:      h.NewStatus,
			PublicNote:     h.PublicNote,
			CreatedAt:      h.CreatedAt,
		})
	}
	return out
}

func trimOptional(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}
