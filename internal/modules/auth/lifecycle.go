package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/phone"
	"go.uber.org/zap"
)

const (
	PhoneChangeStatusPendingCurrent = "PENDING_CURRENT_VERIFICATION"
	PhoneChangeStatusPendingNew     = "PENDING_NEW_VERIFICATION"
	PhoneChangeStatusCompleted      = "COMPLETED"
	PhoneChangeStatusCancelled      = "CANCELLED"
	PhoneChangeStatusExpired        = "EXPIRED"

	AccountDeletionStatusPending   = "PENDING_DELETION"
	AccountDeletionStatusCancelled = "CANCELLED"
	AccountDeletionStatusCompleted = "COMPLETED"

	phoneChangeRequestTTL      = 15 * time.Minute
	accountDeletionGracePeriod = 7 * 24 * time.Hour
)

type PhoneChangeRequest struct {
	ID                  string
	UserID              string
	OldPhone            string
	NewPhone            string
	Status              string
	CurrentOTPRequestID *string
	NewOTPRequestID     *string
	ExpiresAt           time.Time
	CreatedAt           time.Time
	CompletedAt         *time.Time
}

type AccountDeletionRequest struct {
	ID          string
	UserID      string
	Status      string
	Reason      *string
	RequestedAt time.Time
	ScheduledAt time.Time
	CancelledAt *time.Time
	CompletedAt *time.Time
}

// --- Lifecycle DTOs ---

type RequestPhoneChangeInput struct {
	NewPhone string `json:"new_phone" validate:"required"`
}

type VerifyPhoneChangeInput struct {
	RequestID string `json:"request_id" validate:"required"`
	Code      string `json:"code" validate:"required,len=6"`
}

type PhoneChangeResponse struct {
	RequestID      string     `json:"request_id"`
	Status         string     `json:"status"`
	OldPhoneMasked string     `json:"old_phone_masked,omitempty"`
	NewPhoneMasked string     `json:"new_phone_masked,omitempty"`
	PhoneMasked    string     `json:"phone_masked,omitempty"`
	ExpiresAt      time.Time  `json:"expires_at"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
	OTPExpiresIn   int64      `json:"otp_expires_in,omitempty"`
	ResendAfter    int64      `json:"resend_after,omitempty"`
}

type CancelPhoneChangeResponse struct {
	Cancelled bool  `json:"cancelled"`
	Count     int64 `json:"count"`
}

type CreateDeletionRequestInput struct {
	Reason string `json:"reason" validate:"max=1000"`
}

type AccountDeletionResponse struct {
	ID              string     `json:"id"`
	Status          string     `json:"status"`
	Reason          *string    `json:"reason,omitempty"`
	RequestedAt     time.Time  `json:"requested_at"`
	ScheduledAt     time.Time  `json:"scheduled_at"`
	CancelledAt     *time.Time `json:"cancelled_at,omitempty"`
	CompletedAt     *time.Time `json:"completed_at,omitempty"`
	RevokedSessions *int64     `json:"revoked_sessions,omitempty"`
}

// OTPCodeVerifier sends and verifies OTP codes for authenticated account
// lifecycle flows without issuing login sessions. Implemented by *otp.OTPFlowService.
type OTPCodeVerifier interface {
	RequestOTP(ctx context.Context, phone, deviceID, ip, purpose string) (*OtpRequestResult, error)
	VerifyOTPCode(ctx context.Context, requestID, expectedPhone, rawCode string) error
}

// SessionRevoker revokes active sessions for a user. Implemented by *Service.
type SessionRevoker interface {
	DeleteAllSessions(ctx context.Context, userID string, currentSessionID string, includeCurrent bool) (int64, error)
}

// LifecycleRepositoryInterface defines DB operations for phone change and
// account deletion lifecycle requests.
type LifecycleRepositoryInterface interface {
	FindUserByID(ctx context.Context, id string) (User, error)
	FindUserByPhone(ctx context.Context, phone string) (User, error)
	CancelPendingPhoneChangeRequests(ctx context.Context, userID string) (int64, error)
	CreatePhoneChangeRequest(ctx context.Context, req PhoneChangeRequest) (PhoneChangeRequest, error)
	GetPhoneChangeRequestByIDForUser(ctx context.Context, requestID, userID string) (PhoneChangeRequest, error)
	MarkPhoneChangeExpired(ctx context.Context, requestID, userID string) error
	TransitionPhoneChangeToNewVerification(ctx context.Context, requestID, userID, newOTPRequestID string) (PhoneChangeRequest, error)
	CompletePhoneChangeAtomic(ctx context.Context, requestID, userID, newPhone string, onComplete func(ctx context.Context, tx pgx.Tx) error) (PhoneChangeRequest, error)
	GetPendingAccountDeletionRequest(ctx context.Context, userID string) (*AccountDeletionRequest, error)
	GetLatestAccountDeletionRequest(ctx context.Context, userID string) (*AccountDeletionRequest, error)
	CreateAccountDeletionRequest(ctx context.Context, req AccountDeletionRequest) (AccountDeletionRequest, error)
	CancelPendingAccountDeletionRequest(ctx context.Context, userID string) (*AccountDeletionRequest, error)
}

// LifecycleServiceInterface defines the account lifecycle operations used by Handler.
type LifecycleServiceInterface interface {
	RequestPhoneChange(ctx context.Context, userID, rawNewPhone, ip string) (PhoneChangeResponse, error)
	VerifyCurrentPhoneChange(ctx context.Context, userID, requestID, code, ip string) (PhoneChangeResponse, error)
	VerifyNewPhoneChange(ctx context.Context, userID, requestID, code, ip string) (PhoneChangeResponse, error)
	CancelPhoneChange(ctx context.Context, userID, ip string) (CancelPhoneChangeResponse, error)
	RequestAccountDeletion(ctx context.Context, userID, reason, ip string) (AccountDeletionResponse, error)
	GetAccountDeletionRequest(ctx context.Context, userID string) (*AccountDeletionResponse, error)
	CancelAccountDeletionRequest(ctx context.Context, userID, ip string) (AccountDeletionResponse, error)
}

// LifecycleService orchestrates multi-step phone change and account deletion requests.
type LifecycleService struct {
	repo     LifecycleRepositoryInterface
	sessions SessionRevoker
	otp      OTPCodeVerifier
	audit    AuditRecorder
}

func NewLifecycleService(
	repo LifecycleRepositoryInterface,
	sessions SessionRevoker,
	otp OTPCodeVerifier,
	audit AuditRecorder,
) *LifecycleService {
	if audit == nil {
		audit = DefaultAuditRecorder()
	}
	return &LifecycleService{
		repo:     repo,
		sessions: sessions,
		otp:      otp,
		audit:    audit,
	}
}

func (s *LifecycleService) RequestPhoneChange(ctx context.Context, userID, rawNewPhone, ip string) (PhoneChangeResponse, error) {
	if s.otp == nil {
		return PhoneChangeResponse{}, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "OTP flow is not configured", nil)
	}

	newPhone, _, err := phone.Normalize(rawNewPhone)
	if err != nil || !phone.ValidateIranianMobile(newPhone) {
		return PhoneChangeResponse{}, ErrInvalidPhone()
	}

	user, err := s.repo.FindUserByID(ctx, userID)
	if err != nil {
		return PhoneChangeResponse{}, err
	}
	if user.Phone == nil || strings.TrimSpace(*user.Phone) == "" {
		return PhoneChangeResponse{}, apperrors.New(http.StatusBadRequest, "NO_CURRENT_PHONE", "no phone number is linked to this account; link a phone first", nil)
	}
	oldPhone := *user.Phone
	if oldPhone == newPhone {
		return PhoneChangeResponse{}, apperrors.New(http.StatusConflict, "PHONE_UNCHANGED", "new phone number must be different from current phone number", nil)
	}

	existing, err := s.repo.FindUserByPhone(ctx, newPhone)
	if err == nil && existing.ID != userID {
		return PhoneChangeResponse{}, ErrPhoneAlreadyRegistered()
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return PhoneChangeResponse{}, err
	}

	if _, err := s.repo.CancelPendingPhoneChangeRequests(ctx, userID); err != nil {
		return PhoneChangeResponse{}, err
	}

	otpRes, err := s.otp.RequestOTP(ctx, oldPhone, "", ip, "phone_change_current")
	if err != nil {
		return PhoneChangeResponse{}, err
	}

	now := time.Now().UTC()
	req := PhoneChangeRequest{
		ID:                  uuid.NewString(),
		UserID:              userID,
		OldPhone:            oldPhone,
		NewPhone:            newPhone,
		Status:              PhoneChangeStatusPendingCurrent,
		CurrentOTPRequestID: &otpRes.RequestID,
		ExpiresAt:           now.Add(phoneChangeRequestTTL),
	}

	created, err := s.repo.CreatePhoneChangeRequest(ctx, req)
	if err != nil {
		return PhoneChangeResponse{}, err
	}

	_ = s.audit.Record(ctx, EventPhoneChangeRequested, &userID, map[string]any{
		"request_id":       created.ID,
		"old_phone_masked": MaskPhone(oldPhone),
		"new_phone_masked": MaskPhone(newPhone),
		"ip":               ip,
	})

	return PhoneChangeResponse{
		RequestID:      created.ID,
		Status:         created.Status,
		OldPhoneMasked: MaskPhone(oldPhone),
		NewPhoneMasked: MaskPhone(newPhone),
		ExpiresAt:      created.ExpiresAt,
		OTPExpiresIn:   otpRes.ExpiresIn,
		ResendAfter:    otpRes.ResendAfter,
	}, nil
}

func (s *LifecycleService) VerifyCurrentPhoneChange(ctx context.Context, userID, requestID, code, ip string) (PhoneChangeResponse, error) {
	if s.otp == nil {
		return PhoneChangeResponse{}, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "OTP flow is not configured", nil)
	}

	req, err := s.repo.GetPhoneChangeRequestByIDForUser(ctx, requestID, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PhoneChangeResponse{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "phone change request not found", nil)
		}
		return PhoneChangeResponse{}, err
	}

	if req.Status != PhoneChangeStatusPendingCurrent {
		return PhoneChangeResponse{}, apperrors.New(http.StatusConflict, "INVALID_REQUEST_STATE", "phone change request is not awaiting current phone verification", nil)
	}
	if time.Now().After(req.ExpiresAt) {
		_ = s.repo.MarkPhoneChangeExpired(ctx, req.ID, userID)
		return PhoneChangeResponse{}, apperrors.New(http.StatusGone, "REQUEST_EXPIRED", "phone change request has expired", nil)
	}
	if req.CurrentOTPRequestID == nil || *req.CurrentOTPRequestID == "" {
		return PhoneChangeResponse{}, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "missing current phone verification request", nil)
	}

	if err := s.otp.VerifyOTPCode(ctx, *req.CurrentOTPRequestID, req.OldPhone, code); err != nil {
		return PhoneChangeResponse{}, err
	}

	// Re-check uniqueness before sending OTP to the new phone.
	existing, err := s.repo.FindUserByPhone(ctx, req.NewPhone)
	if err == nil && existing.ID != userID {
		return PhoneChangeResponse{}, ErrPhoneAlreadyRegistered()
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return PhoneChangeResponse{}, err
	}

	otpRes, err := s.otp.RequestOTP(ctx, req.NewPhone, "", ip, "phone_change_new")
	if err != nil {
		return PhoneChangeResponse{}, err
	}

	updated, err := s.repo.TransitionPhoneChangeToNewVerification(ctx, req.ID, userID, otpRes.RequestID)
	if err != nil {
		return PhoneChangeResponse{}, err
	}

	return PhoneChangeResponse{
		RequestID:      updated.ID,
		Status:         updated.Status,
		OldPhoneMasked: MaskPhone(updated.OldPhone),
		NewPhoneMasked: MaskPhone(updated.NewPhone),
		ExpiresAt:      updated.ExpiresAt,
		OTPExpiresIn:   otpRes.ExpiresIn,
		ResendAfter:    otpRes.ResendAfter,
	}, nil
}

func (s *LifecycleService) VerifyNewPhoneChange(ctx context.Context, userID, requestID, code, ip string) (PhoneChangeResponse, error) {
	if s.otp == nil {
		return PhoneChangeResponse{}, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "OTP flow is not configured", nil)
	}

	req, err := s.repo.GetPhoneChangeRequestByIDForUser(ctx, requestID, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PhoneChangeResponse{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "phone change request not found", nil)
		}
		return PhoneChangeResponse{}, err
	}

	if req.Status != PhoneChangeStatusPendingNew {
		return PhoneChangeResponse{}, apperrors.New(http.StatusConflict, "INVALID_REQUEST_STATE", "phone change request is not awaiting new phone verification", nil)
	}
	if time.Now().After(req.ExpiresAt) {
		_ = s.repo.MarkPhoneChangeExpired(ctx, req.ID, userID)
		return PhoneChangeResponse{}, apperrors.New(http.StatusGone, "REQUEST_EXPIRED", "phone change request has expired", nil)
	}
	if req.NewOTPRequestID == nil || *req.NewOTPRequestID == "" {
		return PhoneChangeResponse{}, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "missing new phone verification request", nil)
	}

	if err := s.otp.VerifyOTPCode(ctx, *req.NewOTPRequestID, req.NewPhone, code); err != nil {
		return PhoneChangeResponse{}, err
	}

	completed, err := s.repo.CompletePhoneChangeAtomic(ctx, req.ID, userID, req.NewPhone, func(ctx context.Context, tx pgx.Tx) error {
		return s.audit.RecordWithTx(ctx, tx, EventPhoneChangeCompleted, &userID, &userID, map[string]any{
			"request_id":       req.ID,
			"old_phone_masked": MaskPhone(req.OldPhone),
			"new_phone_masked": MaskPhone(req.NewPhone),
			"ip":               ip,
		})
	})
	if err != nil {
		return PhoneChangeResponse{}, err
	}

	return PhoneChangeResponse{
		RequestID:   completed.ID,
		Status:      completed.Status,
		PhoneMasked: MaskPhone(completed.NewPhone),
		ExpiresAt:   completed.ExpiresAt,
		CompletedAt: completed.CompletedAt,
	}, nil
}

func (s *LifecycleService) CancelPhoneChange(ctx context.Context, userID, ip string) (CancelPhoneChangeResponse, error) {
	count, err := s.repo.CancelPendingPhoneChangeRequests(ctx, userID)
	if err != nil {
		return CancelPhoneChangeResponse{}, err
	}
	if count > 0 {
		_ = s.audit.Record(ctx, EventPhoneChangeCancelled, &userID, map[string]any{
			"ip": ip,
		})
	}
	return CancelPhoneChangeResponse{
		Cancelled: count > 0,
		Count:     count,
	}, nil
}

func (s *LifecycleService) RequestAccountDeletion(ctx context.Context, userID, reason, ip string) (AccountDeletionResponse, error) {
	existing, err := s.repo.GetPendingAccountDeletionRequest(ctx, userID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return AccountDeletionResponse{}, err
	}
	if existing != nil {
		return AccountDeletionResponse{}, apperrors.New(http.StatusConflict, "DELETION_REQUEST_EXISTS", "a deletion request is already pending", nil)
	}

	var reasonPtr *string
	trimmed := strings.TrimSpace(reason)
	if trimmed != "" {
		reasonPtr = &trimmed
	}

	now := time.Now().UTC()
	req := AccountDeletionRequest{
		ID:          uuid.NewString(),
		UserID:      userID,
		Status:      AccountDeletionStatusPending,
		Reason:      reasonPtr,
		RequestedAt: now,
		ScheduledAt: now.Add(accountDeletionGracePeriod),
	}

	created, err := s.repo.CreateAccountDeletionRequest(ctx, req)
	if err != nil {
		return AccountDeletionResponse{}, err
	}

	var revoked int64
	if s.sessions != nil {
		revoked, err = s.sessions.DeleteAllSessions(ctx, userID, "", true)
		if err != nil {
			zap.L().Warn("failed to revoke sessions on deletion request", zap.String("user_id", userID), zap.Error(err))
		}
	}

	_ = s.audit.Record(ctx, EventAccountDeletionRequested, &userID, map[string]any{
		"request_id":   created.ID,
		"reason":       trimmed,
		"scheduled_at": created.ScheduledAt.Format(time.RFC3339),
		"ip":           ip,
	})

	return AccountDeletionResponse{
		ID:              created.ID,
		Status:          created.Status,
		Reason:          created.Reason,
		RequestedAt:     created.RequestedAt,
		ScheduledAt:     created.ScheduledAt,
		CancelledAt:     created.CancelledAt,
		CompletedAt:     created.CompletedAt,
		RevokedSessions: &revoked,
	}, nil
}

func (s *LifecycleService) GetAccountDeletionRequest(ctx context.Context, userID string) (*AccountDeletionResponse, error) {
	req, err := s.repo.GetLatestAccountDeletionRequest(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return toAccountDeletionResponse(req), nil
}

func (s *LifecycleService) CancelAccountDeletionRequest(ctx context.Context, userID, ip string) (AccountDeletionResponse, error) {
	cancelled, err := s.repo.CancelPendingAccountDeletionRequest(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AccountDeletionResponse{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "no pending deletion request found", nil)
		}
		return AccountDeletionResponse{}, err
	}

	_ = s.audit.Record(ctx, EventAccountDeletionCancelled, &userID, map[string]any{
		"request_id": cancelled.ID,
		"ip":         ip,
	})

	return *toAccountDeletionResponse(cancelled), nil
}

func toAccountDeletionResponse(req *AccountDeletionRequest) *AccountDeletionResponse {
	if req == nil {
		return nil
	}
	return &AccountDeletionResponse{
		ID:          req.ID,
		Status:      req.Status,
		Reason:      req.Reason,
		RequestedAt: req.RequestedAt,
		ScheduledAt: req.ScheduledAt,
		CancelledAt: req.CancelledAt,
		CompletedAt: req.CompletedAt,
	}
}

// --- Repository methods for lifecycle tables ---

func scanPhoneChangeRequest(row pgx.Row) (PhoneChangeRequest, error) {
	var r PhoneChangeRequest
	err := row.Scan(
		&r.ID,
		&r.UserID,
		&r.OldPhone,
		&r.NewPhone,
		&r.Status,
		&r.CurrentOTPRequestID,
		&r.NewOTPRequestID,
		&r.ExpiresAt,
		&r.CreatedAt,
		&r.CompletedAt,
	)
	return r, err
}

func (r *Repository) CancelPendingPhoneChangeRequests(ctx context.Context, userID string) (int64, error) {
	tag, err := r.db.Exec(ctx, `
		UPDATE phone_change_requests
		SET status = $2
		WHERE user_id = $1
		  AND status IN ($3, $4)
	`, userID, PhoneChangeStatusCancelled, PhoneChangeStatusPendingCurrent, PhoneChangeStatusPendingNew)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (r *Repository) CreatePhoneChangeRequest(ctx context.Context, req PhoneChangeRequest) (PhoneChangeRequest, error) {
	row := r.db.QueryRow(ctx, `
		INSERT INTO phone_change_requests (
			id, user_id, old_phone, new_phone, status, current_otp_request_id, new_otp_request_id, expires_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, user_id, old_phone, new_phone, status, current_otp_request_id, new_otp_request_id, expires_at, created_at, completed_at
	`, req.ID, req.UserID, req.OldPhone, req.NewPhone, req.Status, req.CurrentOTPRequestID, req.NewOTPRequestID, req.ExpiresAt)
	return scanPhoneChangeRequest(row)
}

func (r *Repository) GetPhoneChangeRequestByIDForUser(ctx context.Context, requestID, userID string) (PhoneChangeRequest, error) {
	row := r.db.QueryRow(ctx, `
		SELECT id, user_id, old_phone, new_phone, status, current_otp_request_id, new_otp_request_id, expires_at, created_at, completed_at
		FROM phone_change_requests
		WHERE id = $1 AND user_id = $2
		LIMIT 1
	`, requestID, userID)
	return scanPhoneChangeRequest(row)
}

func (r *Repository) MarkPhoneChangeExpired(ctx context.Context, requestID, userID string) error {
	_, err := r.db.Exec(ctx, `
		UPDATE phone_change_requests
		SET status = $3
		WHERE id = $1 AND user_id = $2
		  AND status IN ($4, $5)
	`, requestID, userID, PhoneChangeStatusExpired, PhoneChangeStatusPendingCurrent, PhoneChangeStatusPendingNew)
	return err
}

func (r *Repository) TransitionPhoneChangeToNewVerification(ctx context.Context, requestID, userID, newOTPRequestID string) (PhoneChangeRequest, error) {
	row := r.db.QueryRow(ctx, `
		UPDATE phone_change_requests
		SET status = $4, new_otp_request_id = $3
		WHERE id = $1 AND user_id = $2
		  AND status = $5
		  AND expires_at > NOW()
		RETURNING id, user_id, old_phone, new_phone, status, current_otp_request_id, new_otp_request_id, expires_at, created_at, completed_at
	`, requestID, userID, newOTPRequestID, PhoneChangeStatusPendingNew, PhoneChangeStatusPendingCurrent)
	updated, err := scanPhoneChangeRequest(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return PhoneChangeRequest{}, apperrors.New(http.StatusConflict, "INVALID_REQUEST_STATE", "phone change request could not be transitioned", nil)
	}
	return updated, err
}

func (r *Repository) CompletePhoneChangeAtomic(
	ctx context.Context,
	requestID, userID, newPhone string,
	onComplete func(ctx context.Context, tx pgx.Tx) error,
) (PhoneChangeRequest, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return PhoneChangeRequest{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Re-check phone uniqueness inside the transaction.
	var existingID string
	err = tx.QueryRow(ctx, `SELECT id FROM users WHERE phone = $1 AND id <> $2 LIMIT 1`, newPhone, userID).Scan(&existingID)
	if err == nil {
		return PhoneChangeRequest{}, ErrPhoneAlreadyRegistered()
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return PhoneChangeRequest{}, err
	}

	completed, err := scanPhoneChangeRequest(tx.QueryRow(ctx, `
		UPDATE phone_change_requests
		SET status = $3, completed_at = NOW()
		WHERE id = $1 AND user_id = $2
		  AND status = $4
		  AND expires_at > NOW()
		RETURNING id, user_id, old_phone, new_phone, status, current_otp_request_id, new_otp_request_id, expires_at, created_at, completed_at
	`, requestID, userID, PhoneChangeStatusCompleted, PhoneChangeStatusPendingNew))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PhoneChangeRequest{}, apperrors.New(http.StatusConflict, "INVALID_REQUEST_STATE", "phone change request is no longer valid or has expired", nil)
		}
		return PhoneChangeRequest{}, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE users
		SET phone = $1, phone_verified_at = NOW(), updated_at = NOW()
		WHERE id = $2
	`, newPhone, userID); err != nil {
		if isUniqueViolation(err) {
			return PhoneChangeRequest{}, ErrPhoneAlreadyRegistered()
		}
		return PhoneChangeRequest{}, err
	}

	if onComplete != nil {
		if err := onComplete(ctx, tx); err != nil {
			return PhoneChangeRequest{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return PhoneChangeRequest{}, err
	}
	return completed, nil
}

func scanAccountDeletionRequest(row pgx.Row) (*AccountDeletionRequest, error) {
	var r AccountDeletionRequest
	err := row.Scan(
		&r.ID,
		&r.UserID,
		&r.Status,
		&r.Reason,
		&r.RequestedAt,
		&r.ScheduledAt,
		&r.CancelledAt,
		&r.CompletedAt,
	)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (r *Repository) GetPendingAccountDeletionRequest(ctx context.Context, userID string) (*AccountDeletionRequest, error) {
	row := r.db.QueryRow(ctx, `
		SELECT id, user_id, status, reason, requested_at, scheduled_at, cancelled_at, completed_at
		FROM account_deletion_requests
		WHERE user_id = $1 AND status = $2
		ORDER BY requested_at DESC
		LIMIT 1
	`, userID, AccountDeletionStatusPending)
	return scanAccountDeletionRequest(row)
}

func (r *Repository) GetLatestAccountDeletionRequest(ctx context.Context, userID string) (*AccountDeletionRequest, error) {
	row := r.db.QueryRow(ctx, `
		SELECT id, user_id, status, reason, requested_at, scheduled_at, cancelled_at, completed_at
		FROM account_deletion_requests
		WHERE user_id = $1
		ORDER BY requested_at DESC
		LIMIT 1
	`, userID)
	return scanAccountDeletionRequest(row)
}

func (r *Repository) CreateAccountDeletionRequest(ctx context.Context, req AccountDeletionRequest) (AccountDeletionRequest, error) {
	created, err := scanAccountDeletionRequest(r.db.QueryRow(ctx, `
		INSERT INTO account_deletion_requests (
			id, user_id, status, reason, requested_at, scheduled_at
		) VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, user_id, status, reason, requested_at, scheduled_at, cancelled_at, completed_at
	`, req.ID, req.UserID, req.Status, req.Reason, req.RequestedAt, req.ScheduledAt))
	if err != nil {
		return AccountDeletionRequest{}, err
	}
	return *created, nil
}

func (r *Repository) CancelPendingAccountDeletionRequest(ctx context.Context, userID string) (*AccountDeletionRequest, error) {
	row := r.db.QueryRow(ctx, `
		UPDATE account_deletion_requests
		SET status = $3, cancelled_at = NOW()
		WHERE id = (
			SELECT id FROM account_deletion_requests
			WHERE user_id = $1 AND status = $2
			ORDER BY requested_at DESC
			LIMIT 1
		)
		RETURNING id, user_id, status, reason, requested_at, scheduled_at, cancelled_at, completed_at
	`, userID, AccountDeletionStatusPending, AccountDeletionStatusCancelled)
	return scanAccountDeletionRequest(row)
}
