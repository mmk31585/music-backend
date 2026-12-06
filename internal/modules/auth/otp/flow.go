package otp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/phone"
	"github.com/mmk31585/music-backend/internal/modules/auth"
	"github.com/mmk31585/music-backend/internal/platform/sms"
	"github.com/mmk31585/music-backend/internal/platform/sms/limiter"
	"go.uber.org/zap"
)

// OTPFlowService orchestrates phone+OTP authentication: request/resend/verify,
// user creation, session creation, and token signing. Lives in the otp package
// so it can use otp.Repository methods within transactions; auth does not
// import otp, so no circular dependency.
type OTPFlowService struct {
	otpSvc      *Service
	otpRepo     *Repository
	authRepo    auth.RepositoryInterface
	tokens      *auth.TokenManager
	limiter     limiter.Limiter
	smsProvider sms.Provider
	audit       auth.AuditRecorder
	accessTTL   time.Duration
	refreshTTL  time.Duration
	otpDevMode  bool
	db          *pgxpool.Pool
}

// NewOTPFlowService constructs the phone+OTP flow service.
func NewOTPFlowService(
	otpSvc *Service,
	authRepo auth.RepositoryInterface,
	tokens *auth.TokenManager,
	lim limiter.Limiter,
	sms sms.Provider,
	audit auth.AuditRecorder,
	otpDevMode bool,
	db *pgxpool.Pool,
) *OTPFlowService {
	return &OTPFlowService{
		otpSvc:      otpSvc,
		otpRepo:     NewRepository(db),
		authRepo:    authRepo,
		tokens:      tokens,
		limiter:     lim,
		smsProvider: sms,
		audit:       audit,
		accessTTL:   tokens.AccessTTL(),
		refreshTTL:  tokens.RefreshTTL(),
		otpDevMode:  otpDevMode,
		db:          db,
	}
}

// OtpRequestResult is the outcome of RequestOTP.
type OtpRequestResult = auth.OtpRequestResult

// RequestOTP validates+normalizes the phone, checks the limiter, issues an OTP,
// and sends it via the SMS provider (fire-and-forget with timeout). The caller
// always gets the same response shape regardless of whether the phone is known
// or the send succeeded, preventing phone enumeration and SMS-pumping feedback.
func (s *OTPFlowService) RequestOTP(ctx context.Context, phoneNumber, deviceID, ip, purpose string) (*OtpRequestResult, error) {
	e164, _, err := phone.Normalize(phoneNumber)
	if err != nil {
		return nil, auth.ErrInvalidPhone()
	}
	if !phone.ValidateIranianMobile(e164) {
		return nil, auth.ErrInvalidPhone()
	}

	allowed, lerr := s.limiter.CheckSend(ctx, e164, deviceID, ip, purpose)
	if lerr != nil {
		return nil, auth.ErrSmsTemporarilyUnavailable()
	}
	if !allowed.Allowed {
		retryAfter := int(allowed.RetryAfter.Seconds())
		if retryAfter < 1 {
			retryAfter = 1
		}
		return nil, auth.ErrRateLimited(retryAfter)
	}

	requestID, codePlain, err := s.otpSvc.Issue(ctx, e164, purpose, deviceID, ip)
	if err != nil {
		zap.L().Warn("otp issue failed", zap.Error(err))
		return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not issue verification code", nil)
	}

	if s.otpDevMode {
		zap.L().Info("dev otp code",
			zap.String("phone", maskPhone(e164)),
			zap.String("request_id", requestID),
			zap.String("code", codePlain),
			zap.String("purpose", purpose),
		)
	}

	_ = s.limiter.RecordSend(ctx, e164, deviceID, ip, purpose)

	go func() {
		sendCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, serr := s.smsProvider.SendOTP(sendCtx, e164, codePlain, requestID); serr != nil {
			zap.L().Warn("sms send failed",
				zap.String("request_id", requestID),
				zap.String("phone", maskPhone(e164)),
				zap.Error(serr),
			)
			_ = s.audit.Record(ctx, "otp_sms_failed", &e164, map[string]any{"request_id": requestID, "error": serr.Error()})
			return
		}
		_ = s.audit.Record(ctx, "otp_sms_sent", &e164, map[string]any{"request_id": requestID})
	}()

	_ = s.audit.Record(ctx, "otp_requested", &e164, map[string]any{"request_id": requestID, "purpose": purpose})

	return &OtpRequestResult{
		RequestID:   requestID,
		ExpiresIn:   int64(s.otpSvc.CodeTTL().Seconds()),
		ResendAfter: int64(s.otpSvc.ResendMinInterval().Seconds()),
	}, nil
}

// ResendOTP invalidates the previous OTP request and issues a new one, subject
// to the resend cooldown. No request → generic error telling the client to
// restart.
func (s *OTPFlowService) ResendOTP(ctx context.Context, requestID, deviceID, ip, purpose string) (*OtpRequestResult, error) {
	req, err := s.otpSvc.FindRequest(ctx, requestID)
	if err != nil {
		return nil, apperrors.New(http.StatusNotFound, string(auth.CodeRateLimited), "request not found or expired; start over", nil)
	}
	e164 := req.Phone

	allowed, lerr := s.limiter.CheckSend(ctx, e164, deviceID, ip, purpose)
	if lerr != nil {
		return nil, auth.ErrSmsTemporarilyUnavailable()
	}
	if !allowed.Allowed {
		retryAfter := int(allowed.RetryAfter.Seconds())
		if retryAfter < 1 {
			retryAfter = 1
		}
		return nil, auth.ErrRateLimited(retryAfter)
	}

	newRequestID, codePlain, err := s.otpSvc.Issue(ctx, e164, purpose, deviceID, ip)
	if err != nil {
		zap.L().Warn("otp resend issue failed", zap.Error(err))
		return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not reissue verification code", nil)
	}

	_ = s.limiter.RecordSend(ctx, e164, deviceID, ip, purpose)

	go func() {
		sendCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, serr := s.smsProvider.SendOTP(sendCtx, e164, codePlain, newRequestID); serr != nil {
			zap.L().Warn("sms resend failed", zap.String("request_id", newRequestID), zap.String("phone", maskPhone(e164)), zap.Error(serr))
		}
	}()

	_ = s.audit.Record(ctx, "otp_resent", &e164, map[string]any{"request_id": newRequestID, "purpose": purpose})

	return &OtpRequestResult{
		RequestID:   newRequestID,
		ExpiresIn:   int64(s.otpSvc.CodeTTL().Seconds()),
		ResendAfter: int64(s.otpSvc.ResendMinInterval().Seconds()),
	}, nil
}

// VerifyOTP verifies the OTP code, then finds/creates the user, checks account
// status, creates a session, and returns tokens. OTP consumption is atomic
// (exactly one concurrent winner); user creation uses INSERT ... ON CONFLICT
// (exactly one user under concurrency).
func (s *OTPFlowService) VerifyOTP(ctx context.Context, requestID, rawCode, username, userAgent, ip string) (*auth.OtpVerifyResponse, error) {
	code := normalizeOTPCode(rawCode)
	if code == "" {
		return nil, auth.ErrOTPInvalid()
	}

	req, err := s.otpSvc.FindRequest(ctx, requestID)
	if err != nil {
		return nil, auth.ErrOTPNotFound()
	}
	e164 := req.Phone

	vAllowed, lerr := s.limiter.CheckVerifyAllowed(ctx, e164)
	if lerr != nil {
		return nil, auth.ErrSmsTemporarilyUnavailable()
	}
	if !vAllowed.Allowed {
		return nil, apperrors.New(http.StatusForbidden, string(auth.CodeOTPAttemptsExceeded), "verify attempts locked; try again later", nil)
	}

	verified, err := s.otpSvc.Verify(ctx, requestID, code)
	if err != nil {
		switch {
		case errors.Is(err, ErrOTPExpired):
			return nil, auth.ErrOTPExpired()
		case errors.Is(err, ErrOTPConsumed):
			return nil, auth.ErrOTPInvalid()
		case errors.Is(err, ErrOTPInvalidated):
			return nil, auth.ErrOTPInvalid()
		case errors.Is(err, ErrOTPMaxAttempts):
			_ = s.limiter.RecordVerifyFailure(ctx, e164)
			return nil, auth.ErrOTPAttemptsExceeded()
		case errors.Is(err, ErrOTPNotFound):
			return nil, auth.ErrOTPNotFound()
		default:
			return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "verification failed", nil)
		}
	}
	if !verified {
		_ = s.limiter.RecordVerifyFailure(ctx, e164)
		return nil, auth.ErrOTPInvalid()
	}

	// One transaction: find/create user → check status → create session → commit.
	tx, err := s.authRepo.BeginTx(ctx)
	if err != nil {
		return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not start session", nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Re-fetch the consumed request within the tx to get the phone.
	consumedReq, err := s.otpRepo.FindByID(ctx, tx, requestID)
	if err != nil {
		return nil, auth.ErrOTPNotFound()
	}
	e164 = consumedReq.Phone

	user, err := s.authRepo.FindUserByPhone(ctx, e164)
	var isNewUser bool
	switch {
	case err == nil:
	case errors.Is(err, pgx.ErrNoRows):
		if strings.TrimSpace(username) == "" {
			return nil, apperrors.New(http.StatusUnprocessableEntity, apperrors.CodeValidation, "username is required for new accounts", nil)
		}
		user, err = s.authRepo.CreateUserWithPhone(ctx, auth.User{
			Phone:       &e164,
			Username:    username,
			DisplayName: username,
			Role:        auth.UserRoleUser,
			Status:      auth.UserStatusActive,
		})
		if err != nil {
			return nil, err
		}
		isNewUser = true
	default:
		return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not look up account", nil)
	}

	switch user.Status {
	case auth.UserStatusSuspended:
		return nil, auth.ErrAccountSuspended()
	case auth.UserStatusDisabled:
		return nil, auth.ErrAccountDisabled()
	case auth.UserStatusDeleted:
		return nil, apperrors.New(http.StatusForbidden, string(auth.CodeAccountDisabled), "account is deleted", nil)
	}

	// Generate refresh token (plaintext) BEFORE CreateSession, which hashes it
	// internally.
	refreshToken, refreshExpiresAt, err := s.tokens.GenerateRefreshToken(user)
	if err != nil {
		return nil, err
	}

	var userAgentPtr *string
	if userAgent != "" {
		userAgentPtr = &userAgent
	}
	var ipPtr *string
	if ip != "" {
		ipPtr = &ip
	}
	sessionID, err := s.authRepo.CreateSession(ctx, user.ID, refreshToken, userAgentPtr, ipPtr, refreshExpiresAt)
	if err != nil {
		return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not create session", nil)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not finalize session", nil)
	}

	accessToken, accessExpiresAt, err := s.tokens.GenerateAccessToken(user, sessionID)
	if err != nil {
		return nil, err
	}

	_ = s.audit.Record(ctx, "otp_verified", &e164, map[string]any{
		"request_id":  requestID,
		"is_new_user": isNewUser,
		"user_id":     user.ID,
	})

	return &auth.OtpVerifyResponse{
		User:         auth.ToAuthUser(user),
		IsNewUser:    isNewUser,
		SessionID:    consumedReq.ID,
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		TokenType:    "Bearer",
		ExpiresIn:    int64(accessExpiresAt.Sub(accessExpiresAt.Add(-s.accessTTL)).Seconds()),
	}, nil
}

// maskPhone returns a masked display form (only last 4 digits visible).
func maskPhone(e164 string) string {
	if len(e164) < 8 {
		return "***"
	}
	return e164[:len(e164)-4] + "****"
}

// normalizeOTPCode trims whitespace and converts Persian/Arabic digits to
// ASCII. Returns empty string for invalid input.
func normalizeOTPCode(raw string) string {
	s := strings.TrimSpace(raw)
	var b strings.Builder
	for _, r := range s {
		d, ok := phone.ToASCIIDigit(r)
		if !ok {
			return ""
		}
		b.WriteByte(d)
	}
	return b.String()
}

// LinkPhone links a phone number to an already authenticated user account.
// It verifies the OTP code and updates the user's phone number.
func (s *OTPFlowService) LinkPhone(ctx context.Context, userID, phoneNumber, code, deviceID, ip string) error {
	e164, _, err := phone.Normalize(phoneNumber)
	if err != nil {
		return auth.ErrInvalidPhone()
	}
	if !phone.ValidateIranianMobile(e164) {
		return auth.ErrInvalidPhone()
	}

	// Check if phone is already linked to another account
	existingUser, err := s.authRepo.FindUserByPhone(ctx, e164)
	if err == nil && existingUser.ID != userID {
		return apperrors.New(http.StatusConflict, apperrors.CodeConflict, "phone number already linked to another account", nil)
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not check phone", nil)
	}

	// Find a valid OTP request for this phone
	// We need to check if there's a consumed OTP request for this phone that matches the code
	// For simplicity, we'll use the OTP service to verify the code against the most recent request
	reqs, err := s.otpRepo.FindByPhone(ctx, nil, e164)
	if err != nil {
		return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not find OTP request", nil)
	}

	var requestID string
	for _, req := range reqs {
		if req.ConsumedAt != nil {
			// This request was consumed, check if it matches
			requestID = req.ID
			break
		}
	}

	if requestID == "" {
		return auth.ErrOTPNotFound()
	}

	// Verify the OTP code
	verified, err := s.otpSvc.Verify(ctx, requestID, code)
	if err != nil {
		switch {
		case errors.Is(err, ErrOTPExpired):
			return auth.ErrOTPExpired()
		case errors.Is(err, ErrOTPConsumed):
			return auth.ErrOTPInvalid()
		case errors.Is(err, ErrOTPInvalidated):
			return auth.ErrOTPInvalid()
		case errors.Is(err, ErrOTPMaxAttempts):
			return auth.ErrOTPAttemptsExceeded()
		case errors.Is(err, ErrOTPNotFound):
			return auth.ErrOTPNotFound()
		default:
			return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "verification failed", nil)
		}
	}
	if !verified {
		return auth.ErrOTPInvalid()
	}

	// Update user's phone number
	return s.authRepo.UpdateUser(ctx, userID, map[string]any{
		"phone":             e164,
		"phone_verified_at": time.Now(),
	})
}
