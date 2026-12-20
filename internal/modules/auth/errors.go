package auth

import (
	"net/http"

	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
)

// OtpErrorCode is a stable machine-readable error code for OTP auth failures.
type OtpErrorCode string

const (
	// CodeInvalidPhone — the phone number is not a valid Iranian mobile.
	CodeInvalidPhone OtpErrorCode = "INVALID_PHONE"
	// CodeOTPInvalid — the OTP code is wrong.
	CodeOTPInvalid OtpErrorCode = "OTP_INVALID"
	// CodeOTPExpired — the OTP code has expired.
	CodeOTPExpired OtpErrorCode = "OTP_EXPIRED"
	// CodeOTPAttemptsExceeded — too many wrong attempts; the OTP request is invalidated.
	CodeOTPAttemptsExceeded OtpErrorCode = "OTP_ATTEMPTS_EXCEEDED"
	// CodeRateLimited — the client is rate-limited; RetryAfter is in Details.
	CodeRateLimited OtpErrorCode = "RATE_LIMITED"
	// CodeSmsTemporarilyUnavailable — the SMS provider could not confirm delivery.
	CodeSmsTemporarilyUnavailable OtpErrorCode = "SMS_TEMPORARILY_UNAVAILABLE"
	// CodeAccountSuspended — the account is suspended.
	CodeAccountSuspended OtpErrorCode = "ACCOUNT_SUSPENDED"
	// CodeAccountDisabled — the account is disabled.
	CodeAccountDisabled OtpErrorCode = "ACCOUNT_DISABLED"
	// CodeInviteRequired — an invite code is required to create a new user.
	CodeInviteRequired OtpErrorCode = "INVITE_REQUIRED"
	// CodeOTPNotFound — the OTP request is not found or expired (generic).
	CodeOTPNotFound OtpErrorCode = "OTP_NOT_FOUND"
	// CodeCompletionTokenInvalid — the signup completion token is missing, malformed, or already used.
	CodeCompletionTokenInvalid OtpErrorCode = "COMPLETION_TOKEN_INVALID"
	// CodeCompletionTokenExpired — the signup completion token has expired.
	CodeCompletionTokenExpired OtpErrorCode = "COMPLETION_TOKEN_EXPIRED"
	// CodeUsernameTaken — the chosen username is already registered.
	CodeUsernameTaken OtpErrorCode = "USERNAME_TAKEN"
	// CodeInvalidUsername — the chosen username does not meet format requirements.
	CodeInvalidUsername OtpErrorCode = "INVALID_USERNAME"
	// CodePhoneAlreadyRegistered — the phone number is already associated with an account.
	CodePhoneAlreadyRegistered OtpErrorCode = "PHONE_ALREADY_REGISTERED"
)

// ErrInvalidPhone returns an INVALID_PHONE error (400).
func ErrInvalidPhone() error {
	return apperrors.New(http.StatusBadRequest, string(CodeInvalidPhone), "invalid phone number", nil)
}

// ErrOTPInvalid returns an OTP_INVALID error (401).
func ErrOTPInvalid() error {
	return apperrors.New(http.StatusUnauthorized, string(CodeOTPInvalid), "invalid verification code", nil)
}

// ErrOTPExpired returns an OTP_EXPIRED error (410).
func ErrOTPExpired() error {
	return apperrors.New(http.StatusGone, string(CodeOTPExpired), "verification code expired", nil)
}

// ErrOTPAttemptsExceeded returns an OTP_ATTEMPTS_EXCEEDED error (403).
func ErrOTPAttemptsExceeded() error {
	return apperrors.New(http.StatusForbidden, string(CodeOTPAttemptsExceeded), "too many failed attempts; request invalidated", nil)
}

// ErrRateLimited returns a RATE_LIMITED error (429) with retry-after seconds.
func ErrRateLimited(retryAfter int) error {
	return apperrors.New(http.StatusTooManyRequests, string(CodeRateLimited), "rate limited; try again later", map[string]any{"retry_after": retryAfter})
}

// ErrSmsTemporarilyUnavailable returns an SMS_TEMPORARILY_UNAVAILABLE error (503).
func ErrSmsTemporarilyUnavailable() error {
	return apperrors.New(http.StatusServiceUnavailable, string(CodeSmsTemporarilyUnavailable), "message could not be sent; please try again later", nil)
}

// ErrAccountSuspended returns an ACCOUNT_SUSPENDED error (403).
func ErrAccountSuspended() error {
	return apperrors.New(http.StatusForbidden, string(CodeAccountSuspended), "account is suspended", nil)
}

// ErrAccountDisabled returns an ACCOUNT_DISABLED error (403).
func ErrAccountDisabled() error {
	return apperrors.New(http.StatusForbidden, string(CodeAccountDisabled), "account is disabled", nil)
}

// ErrInviteRequired returns an INVITE_REQUIRED error (403).
func ErrInviteRequired() error {
	return apperrors.New(http.StatusForbidden, string(CodeInviteRequired), "invite code required to create an account", nil)
}

// ErrOTPNotFound returns an OTP_NOT_FOUND error (404) — generic, never leaks
// whether the request ID exists.
func ErrOTPNotFound() error {
	return apperrors.New(http.StatusNotFound, "OTP_NOT_FOUND", "verification request not found or expired", nil)
}

// ErrCompletionTokenInvalid returns a COMPLETION_TOKEN_INVALID error (401).
func ErrCompletionTokenInvalid() error {
	return apperrors.New(http.StatusUnauthorized, string(CodeCompletionTokenInvalid), "invalid or already used completion token", nil)
}

// ErrCompletionTokenExpired returns a COMPLETION_TOKEN_EXPIRED error (410).
func ErrCompletionTokenExpired() error {
	return apperrors.New(http.StatusGone, string(CodeCompletionTokenExpired), "completion token expired; please verify your phone again", nil)
}

// ErrUsernameTaken returns a USERNAME_TAKEN error (409).
func ErrUsernameTaken() error {
	return apperrors.New(http.StatusConflict, string(CodeUsernameTaken), "username is already taken", nil)
}

// ErrInvalidUsername returns an INVALID_USERNAME error (422).
func ErrInvalidUsername() error {
	return apperrors.New(http.StatusUnprocessableEntity, string(CodeInvalidUsername), "username must be 3-32 characters using letters, numbers, dots, hyphens, or underscores, starting and ending with a letter or number", nil)
}

// ErrPhoneAlreadyRegistered returns a PHONE_ALREADY_REGISTERED error (409).
func ErrPhoneAlreadyRegistered() error {
	return apperrors.New(http.StatusConflict, string(CodePhoneAlreadyRegistered), "phone number is already registered", nil)
}
