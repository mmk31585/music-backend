package otp

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/phone"
	"github.com/mmk31585/music-backend/internal/modules/auth"
	"github.com/mmk31585/music-backend/internal/platform/events"
	"github.com/mmk31585/music-backend/internal/platform/sms"
	"github.com/mmk31585/music-backend/internal/platform/sms/limiter"
	"go.uber.org/zap"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,30}[a-z0-9]$`)

// maxCompletionRetries bounds failed username attempts per completionToken JTI
// before invalidating the token to prevent username enumeration/probing.
const maxCompletionRetries = 10

// otpServiceAPI abstracts otp.Service so OTPFlowService can be unit-tested
// without a live Postgres pool.
type otpServiceAPI interface {
	Issue(ctx context.Context, phone, purpose, deviceID, ip string) (requestID, codePlain string, err error)
	Verify(ctx context.Context, requestID, code string) (verified bool, err error)
	FindRequest(ctx context.Context, requestID string) (*OTPRequest, error)
	FindRequestsByPhone(ctx context.Context, phone string) ([]*OTPRequest, error)
	CodeTTL() time.Duration
	ResendMinInterval() time.Duration
}

// OTPFlowService orchestrates phone+OTP authentication: request/resend/verify,
// 2-step new-user completion with signed completionToken, session creation,
// and token signing. Lives in the otp package so auth does not import otp.
type OTPFlowService struct {
	otpSvc            otpServiceAPI
	authRepo          auth.RepositoryInterface
	tokens            *auth.TokenManager
	limiter           limiter.Limiter
	smsProvider       sms.Provider
	audit             auth.AuditRecorder
	publisher         events.Publisher
	maxActiveSessions int
	accessTTL         time.Duration
	refreshTTL        time.Duration
	otpDevMode        bool
	db                *pgxpool.Pool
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
	return newOTPFlowService(otpSvc, authRepo, tokens, lim, sms, audit, otpDevMode, db)
}

func newOTPFlowService(
	otpSvc otpServiceAPI,
	authRepo auth.RepositoryInterface,
	tokens *auth.TokenManager,
	lim limiter.Limiter,
	sms sms.Provider,
	audit auth.AuditRecorder,
	otpDevMode bool,
	db *pgxpool.Pool,
) *OTPFlowService {
	if audit == nil {
		audit = auth.DefaultAuditRecorder()
	}
	return &OTPFlowService{
		otpSvc:            otpSvc,
		authRepo:          authRepo,
		tokens:            tokens,
		limiter:           lim,
		smsProvider:       sms,
		audit:             audit,
		maxActiveSessions: auth.MaxActiveSessionsDefault,
		accessTTL:         tokens.AccessTTL(),
		refreshTTL:        tokens.RefreshTTL(),
		otpDevMode:        otpDevMode,
		db:                db,
	}
}

// WithPublisher wires an event publisher so user.registered is emitted when a
// new phone-OTP user completes registration.
func (s *OTPFlowService) WithPublisher(p events.Publisher) *OTPFlowService {
	s.publisher = p
	return s
}

// WithMaxActiveSessions overrides the maximum concurrent sessions per user.
func (s *OTPFlowService) WithMaxActiveSessions(n int) *OTPFlowService {
	if n > 0 {
		s.maxActiveSessions = n
	}
	return s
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

	if rerr := s.limiter.RecordSend(ctx, e164, deviceID, ip, purpose); rerr != nil {
		if errors.Is(rerr, limiter.ErrOverCap) {
			retryAfter := int(s.otpSvc.ResendMinInterval().Seconds())
			if retryAfter < 1 {
				retryAfter = 60
			}
			return nil, auth.ErrRateLimited(retryAfter)
		}
		zap.L().Warn("otp limiter record send failed", zap.Error(rerr))
		return nil, auth.ErrSmsTemporarilyUnavailable()
	}

	if s.otpDevMode {
		zap.L().Info("dev otp code",
			zap.String("phone", maskPhone(e164)),
			zap.String("request_id", requestID),
			zap.String("code", codePlain),
			zap.String("purpose", purpose),
		)
	}

	masked := auth.MaskPhone(e164)
	go func() {
		sendCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, serr := s.smsProvider.SendOTP(sendCtx, e164, codePlain, requestID); serr != nil {
			zap.L().Warn("sms send failed",
				zap.String("request_id", requestID),
				zap.String("phone", maskPhone(e164)),
				zap.Error(serr),
			)
			_ = s.audit.Record(sendCtx, "otp_sms_failed", nil, map[string]any{
				"phone_masked":   masked,
				"failure_reason": serr.Error(),
			})
			return
		}
		_ = s.audit.Record(sendCtx, "otp_sms_sent", nil, map[string]any{"phone_masked": masked})
	}()

	_ = s.audit.Record(ctx, auth.EventOTPRequested, nil, map[string]any{
		"phone_masked": masked,
		"ip":           ip,
	})

	return &OtpRequestResult{
		RequestID:   requestID,
		ExpiresIn:   int64(s.otpSvc.CodeTTL().Seconds()),
		ResendAfter: int64(s.otpSvc.ResendMinInterval().Seconds()),
	}, nil
}

// ResendOTP invalidates the previous OTP request and issues a new one, subject
// to the resend cooldown. No request, consumed, or already invalidated request
// → generic error telling the client to restart.
func (s *OTPFlowService) ResendOTP(ctx context.Context, requestID, deviceID, ip, purpose string) (*OtpRequestResult, error) {
	req, err := s.otpSvc.FindRequest(ctx, requestID)
	if err != nil {
		return nil, auth.ErrOTPNotFound()
	}
	if req.ConsumedAt != nil || req.InvalidatedAt != nil {
		return nil, auth.ErrOTPNotFound()
	}
	e164 := req.Phone
	effectivePurpose := strings.TrimSpace(req.Purpose)
	if effectivePurpose == "" {
		effectivePurpose = strings.TrimSpace(purpose)
	}
	if effectivePurpose == "" {
		effectivePurpose = "login"
	}

	allowed, lerr := s.limiter.CheckSend(ctx, e164, deviceID, ip, effectivePurpose)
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

	newRequestID, codePlain, err := s.otpSvc.Issue(ctx, e164, effectivePurpose, deviceID, ip)
	if err != nil {
		zap.L().Warn("otp resend issue failed", zap.Error(err))
		return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not reissue verification code", nil)
	}

	if rerr := s.limiter.RecordSend(ctx, e164, deviceID, ip, effectivePurpose); rerr != nil {
		if errors.Is(rerr, limiter.ErrOverCap) {
			retryAfter := int(s.otpSvc.ResendMinInterval().Seconds())
			if retryAfter < 1 {
				retryAfter = 60
			}
			return nil, auth.ErrRateLimited(retryAfter)
		}
		zap.L().Warn("otp limiter record resend failed", zap.Error(rerr))
		return nil, auth.ErrSmsTemporarilyUnavailable()
	}

	if s.otpDevMode {
		zap.L().Info("dev otp code (resend)",
			zap.String("phone", maskPhone(e164)),
			zap.String("request_id", newRequestID),
			zap.String("code", codePlain),
			zap.String("purpose", effectivePurpose),
		)
	}

	masked := auth.MaskPhone(e164)
	go func() {
		sendCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, serr := s.smsProvider.SendOTP(sendCtx, e164, codePlain, newRequestID); serr != nil {
			zap.L().Warn("sms resend failed", zap.String("request_id", newRequestID), zap.String("phone", maskPhone(e164)), zap.Error(serr))
		}
	}()

	_ = s.audit.Record(ctx, auth.EventOTPRequested, nil, map[string]any{
		"phone_masked": masked,
		"ip":           ip,
	})

	return &OtpRequestResult{
		RequestID:   newRequestID,
		ExpiresIn:   int64(s.otpSvc.CodeTTL().Seconds()),
		ResendAfter: int64(s.otpSvc.ResendMinInterval().Seconds()),
	}, nil
}

// VerifyOTP verifies the OTP code atomically (exactly one concurrent winner).
//   - Existing user: verifies account status, creates a session, and returns
//     access + refresh tokens immediately (requiresCompletion=false).
//   - New user: mints a short-lived, domain-separated completionToken bound to
//     the verified phone and returns { isNewUser: true, requiresCompletion: true,
//     completionToken, completionExpiresIn } so the client can collect a username
//     and call POST /auth/otp/complete.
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
		return nil, mapOTPVerifyError(ctx, s.limiter, e164, err)
	}
	if !verified {
		_ = s.limiter.RecordVerifyFailure(ctx, e164)
		return nil, auth.ErrOTPInvalid()
	}

	masked := auth.MaskPhone(e164)
	user, err := s.authRepo.FindUserByPhone(ctx, e164)
	switch {
	case err == nil:
		// Existing user — check account status and issue session + tokens.
		if statusErr := checkUserLoginAllowed(user); statusErr != nil {
			_ = s.audit.Record(ctx, auth.EventLoginBlockedStatus, &user.ID, map[string]any{
				"phone_masked": masked,
				"ip":           ip,
				"reason":       user.Status,
			})
			return nil, statusErr
		}

		resp, serr := s.issueSessionAndTokens(ctx, user, false, userAgent, ip)
		if serr != nil {
			return nil, serr
		}

		_ = s.audit.Record(ctx, auth.EventOTPVerified, &user.ID, map[string]any{
			"phone_masked": masked,
			"session_id":   resp.SessionID,
			"ip":           ip,
		})
		return resp, nil

	case errors.Is(err, pgx.ErrNoRows):
		// New user — issue a short-lived signed completion token so the user
		// can pick a username in step 2 (POST /auth/otp/complete).
		completionToken, expiresAt, terr := s.tokens.GenerateCompletionToken(e164, requestID)
		if terr != nil {
			return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not create completion token", nil)
		}

		expiresIn := int64(time.Until(expiresAt).Seconds())
		if expiresIn < 1 {
			expiresIn = int64(s.tokens.CompletionTTL().Seconds())
		}

		_ = s.audit.Record(ctx, auth.EventOTPVerified, nil, map[string]any{
			"phone_masked": masked,
			"ip":           ip,
		})

		return &auth.OtpVerifyResponse{
			IsNewUser:           true,
			RequiresCompletion:  true,
			CompletionToken:     completionToken,
			CompletionExpiresIn: expiresIn,
		}, nil

	default:
		return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not look up account", nil)
	}
}

// CompleteOTP finishes step 2 of new-user phone+OTP registration. It validates
// the signed completionToken and chosen username, creates the user and initial
// session, marks the completionToken JTI consumed, emits user.registered, and
// returns access + refresh tokens.
//
// If the chosen username is already taken, the completionToken is NOT consumed
// so the user can retry immediately with another username before it expires.
func (s *OTPFlowService) CompleteOTP(ctx context.Context, completionToken, rawUsername, rawDisplayName, userAgent, ip string) (*auth.OtpVerifyResponse, error) {
	claims, err := s.tokens.ParseCompletionToken(strings.TrimSpace(completionToken))
	if err != nil {
		return nil, err
	}

	consumed, cerr := s.tokens.IsCompletionJTIConsumed(ctx, claims.ID)
	if cerr != nil {
		zap.L().Warn("failed to check completion token consumption", zap.Error(cerr))
	}
	if consumed {
		return nil, auth.ErrCompletionTokenInvalid()
	}

	username, ok := normalizeAndValidateUsername(rawUsername)
	if !ok {
		if s.recordCompletionRetryAndShouldInvalidate(ctx, claims) {
			return nil, auth.ErrCompletionTokenInvalid()
		}
		return nil, auth.ErrInvalidUsername()
	}

	displayName := strings.TrimSpace(rawDisplayName)
	if displayName == "" {
		displayName = username
	}

	e164 := claims.Phone
	masked := auth.MaskPhone(e164)

	// Guard against replaying a completion token after the phone already has
	// an account (e.g. Redis was flushed or unavailable).
	if _, ferr := s.authRepo.FindUserByPhone(ctx, e164); ferr == nil {
		s.consumeCompletionToken(ctx, claims)
		return nil, auth.ErrCompletionTokenInvalid()
	} else if !errors.Is(ferr, pgx.ErrNoRows) {
		return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not look up account", nil)
	}

	user, err := s.authRepo.CreateUserWithPhone(ctx, auth.User{
		Phone:       &e164,
		Username:    username,
		DisplayName: displayName,
		Role:        auth.UserRoleUser,
		Status:      auth.UserStatusActive,
	})
	if err != nil {
		// On username conflict, keep completionToken usable so the user can
		// pick another username without requesting a new SMS code.
		var appErr *apperrors.AppError
		if errors.As(err, &appErr) {
			if appErr.Code == string(auth.CodeUsernameTaken) {
				if s.recordCompletionRetryAndShouldInvalidate(ctx, claims) {
					return nil, auth.ErrCompletionTokenInvalid()
				}
				return nil, err
			}
			if appErr.Code == string(auth.CodePhoneAlreadyRegistered) {
				s.consumeCompletionToken(ctx, claims)
				return nil, auth.ErrCompletionTokenInvalid()
			}
			return nil, err
		}
		return nil, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not create account", nil)
	}

	// Mark the completion token single-use now that the account is created.
	s.consumeCompletionToken(ctx, claims)

	// Emit user.registered so downstream consumers (welcome notification, etc.) run.
	if s.publisher != nil {
		if uid, perr := uuid.Parse(user.ID); perr == nil {
			if pubErr := s.publisher.Publish(ctx, events.UserRegisteredEvent{
				BaseEvent: events.NewBaseEvent(),
				UserID:    uid,
			}); pubErr != nil {
				zap.L().Warn("failed to publish user.registered event", zap.Error(pubErr))
			}
		}
	}

	resp, err := s.issueSessionAndTokens(ctx, user, true, userAgent, ip)
	if err != nil {
		return nil, err
	}

	_ = s.audit.Record(ctx, auth.EventLoginSuccess, &user.ID, map[string]any{
		"phone_masked": masked,
		"session_id":   resp.SessionID,
		"ip":           ip,
		"user_agent":   userAgent,
	})

	return resp, nil
}

// issueSessionAndTokens enforces maxActiveSessions, creates an auth_sessions
// row, and mints matching access + refresh tokens.
func (s *OTPFlowService) issueSessionAndTokens(ctx context.Context, user auth.User, isNewUser bool, userAgent, ip string) (*auth.OtpVerifyResponse, error) {
	if s.maxActiveSessions > 0 {
		if activeCount, err := s.authRepo.CountActiveSessions(ctx, user.ID); err == nil && activeCount >= s.maxActiveSessions {
			if sessions, lerr := s.authRepo.ListSessionsForUser(ctx, user.ID); lerr == nil && len(sessions) > 0 {
				lru := sessions[len(sessions)-1]
				revoked, rerr := s.authRepo.RevokeSession(ctx, lru.ID, "max sessions")
				if rerr != nil {
					zap.L().Warn("failed to evict LRU session", zap.String("session_id", lru.ID), zap.Error(rerr))
				} else if revoked {
					if merr := s.tokens.MarkSessionRevoked(ctx, lru.ID, s.accessTTL); merr != nil {
						zap.L().Warn("failed to mark evicted session revoked in redis", zap.String("session_id", lru.ID), zap.Error(merr))
					}
				}
			}
		}
	}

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

	accessToken, _, err := s.tokens.GenerateAccessToken(user, sessionID)
	if err != nil {
		return nil, err
	}

	authUser := auth.ToAuthUser(user)
	return &auth.OtpVerifyResponse{
		User:               &authUser,
		IsNewUser:          isNewUser,
		RequiresCompletion: false,
		SessionID:          sessionID,
		AccessToken:        accessToken,
		RefreshToken:       refreshToken,
		TokenType:          "Bearer",
		ExpiresIn:          int64(s.accessTTL.Seconds()),
	}, nil
}

func (s *OTPFlowService) consumeCompletionToken(ctx context.Context, claims *auth.CompletionClaims) {
	ttl := s.remainingCompletionTTL(claims)
	if err := s.tokens.MarkCompletionJTIConsumed(ctx, claims.ID, ttl); err != nil {
		zap.L().Warn("failed to mark completion token consumed", zap.Error(err))
	}
}

func (s *OTPFlowService) remainingCompletionTTL(claims *auth.CompletionClaims) time.Duration {
	ttl := s.tokens.CompletionTTL()
	if claims.ExpiresAt != nil {
		if remaining := time.Until(claims.ExpiresAt.Time); remaining > 0 {
			ttl = remaining
		}
	}
	return ttl
}

// recordCompletionRetryAndShouldInvalidate tracks failed username attempts for
// a completionToken JTI and invalidates the token once maxCompletionRetries is
// reached so a single token cannot be used for unbounded username probing.
func (s *OTPFlowService) recordCompletionRetryAndShouldInvalidate(ctx context.Context, claims *auth.CompletionClaims) bool {
	attempts, err := s.tokens.IncrementCompletionAttempts(ctx, claims.ID, s.remainingCompletionTTL(claims))
	if err != nil {
		zap.L().Warn("failed to increment completion token attempts", zap.Error(err))
		return false
	}
	if attempts >= maxCompletionRetries {
		s.consumeCompletionToken(ctx, claims)
		return true
	}
	return false
}

func checkUserLoginAllowed(user auth.User) error {
	switch user.Status {
	case auth.UserStatusSuspended:
		return auth.ErrAccountSuspended()
	case auth.UserStatusDisabled:
		return auth.ErrAccountDisabled()
	case auth.UserStatusDeleted:
		return apperrors.New(http.StatusForbidden, string(auth.CodeAccountDisabled), "account is deleted", nil)
	}
	if !user.IsActive {
		return auth.ErrAccountDisabled()
	}
	return nil
}

func mapOTPVerifyError(ctx context.Context, lim limiter.Limiter, e164 string, err error) error {
	switch {
	case errors.Is(err, ErrOTPExpired):
		return auth.ErrOTPExpired()
	case errors.Is(err, ErrOTPConsumed):
		return auth.ErrOTPInvalid()
	case errors.Is(err, ErrOTPInvalidated):
		return auth.ErrOTPInvalid()
	case errors.Is(err, ErrOTPMaxAttempts):
		_ = lim.RecordVerifyFailure(ctx, e164)
		return auth.ErrOTPAttemptsExceeded()
	case errors.Is(err, ErrOTPNotFound):
		return auth.ErrOTPNotFound()
	default:
		return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "verification failed", nil)
	}
}

// normalizeAndValidateUsername trims and lowercases raw and verifies it matches
// 3-32 ASCII characters (letters, digits, '.', '-', '_'), starting and ending
// with an alphanumeric character and containing no consecutive dots.
func normalizeAndValidateUsername(raw string) (string, bool) {
	u := strings.ToLower(strings.TrimSpace(raw))
	if !usernamePattern.MatchString(u) || strings.Contains(u, "..") {
		return "", false
	}
	return u, true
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
// It verifies the latest active OTP code for the phone and updates the user's
// phone number.
func (s *OTPFlowService) LinkPhone(ctx context.Context, userID, phoneNumber, rawCode, deviceID, ip string) error {
	e164, _, err := phone.Normalize(phoneNumber)
	if err != nil {
		return auth.ErrInvalidPhone()
	}
	if !phone.ValidateIranianMobile(e164) {
		return auth.ErrInvalidPhone()
	}

	code := normalizeOTPCode(rawCode)
	if code == "" {
		return auth.ErrOTPInvalid()
	}

	// Check if phone is already linked to another account.
	existingUser, err := s.authRepo.FindUserByPhone(ctx, e164)
	if err == nil && existingUser.ID != userID {
		return auth.ErrPhoneAlreadyRegistered()
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not check phone", nil)
	}

	// Enforce per-phone verify lockout before touching OTP verification.
	vAllowed, lerr := s.limiter.CheckVerifyAllowed(ctx, e164)
	if lerr != nil {
		return auth.ErrSmsTemporarilyUnavailable()
	}
	if !vAllowed.Allowed {
		return apperrors.New(http.StatusForbidden, string(auth.CodeOTPAttemptsExceeded), "verify attempts locked; try again later", nil)
	}

	// Find the latest active (unconsumed, uninvalidated, unexpired, valid purpose) OTP request for this phone.
	reqs, err := s.otpSvc.FindRequestsByPhone(ctx, e164)
	if err != nil {
		return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not find OTP request", nil)
	}

	now := time.Now()
	var requestID string
	foundExpired := false
	for _, req := range reqs {
		if req.ConsumedAt != nil || req.InvalidatedAt != nil {
			continue
		}
		if req.Purpose != "" && req.Purpose != "link" && req.Purpose != "login" {
			continue
		}
		if !req.ExpiresAt.IsZero() && !req.ExpiresAt.After(now) {
			foundExpired = true
			continue
		}
		requestID = req.ID
		break
	}
	if requestID == "" {
		if foundExpired {
			return auth.ErrOTPExpired()
		}
		return auth.ErrOTPNotFound()
	}

	verified, err := s.otpSvc.Verify(ctx, requestID, code)
	if err != nil {
		return mapOTPVerifyError(ctx, s.limiter, e164, err)
	}
	if !verified {
		_ = s.limiter.RecordVerifyFailure(ctx, e164)
		return auth.ErrOTPInvalid()
	}

	if err := s.authRepo.UpdateUser(ctx, userID, map[string]any{
		"phone":             e164,
		"phone_verified_at": time.Now(),
	}); err != nil {
		return err
	}

	_ = s.audit.Record(ctx, auth.EventPhoneLinked, &userID, map[string]any{
		"phone_masked": auth.MaskPhone(e164),
		"ip":           ip,
	})
	return nil
}

// VerifyOTPCode verifies an OTP code for a specific request ID and expected
// phone number without issuing a login session or tokens. Used by
// authenticated multi-step account lifecycle flows (such as phone change).
func (s *OTPFlowService) VerifyOTPCode(ctx context.Context, requestID, expectedPhone, rawCode string) error {
	e164, _, err := phone.Normalize(expectedPhone)
	if err != nil {
		return auth.ErrInvalidPhone()
	}
	code := normalizeOTPCode(rawCode)
	if code == "" {
		return auth.ErrOTPInvalid()
	}

	req, err := s.otpSvc.FindRequest(ctx, requestID)
	if err != nil {
		return auth.ErrOTPNotFound()
	}
	if req.Phone != e164 {
		return auth.ErrOTPNotFound()
	}

	vAllowed, lerr := s.limiter.CheckVerifyAllowed(ctx, e164)
	if lerr != nil {
		return auth.ErrSmsTemporarilyUnavailable()
	}
	if !vAllowed.Allowed {
		return apperrors.New(http.StatusForbidden, string(auth.CodeOTPAttemptsExceeded), "verify attempts locked; try again later", nil)
	}

	verified, err := s.otpSvc.Verify(ctx, requestID, code)
	if err != nil {
		return mapOTPVerifyError(ctx, s.limiter, e164, err)
	}
	if !verified {
		_ = s.limiter.RecordVerifyFailure(ctx, e164)
		return auth.ErrOTPInvalid()
	}

	return nil
}
