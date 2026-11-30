package otp

import "errors"

var (
	// ErrOTPExpired is returned when the request's TTL has elapsed.
	ErrOTPExpired = errors.New("otp expired")
	// ErrOTPConsumed is returned when the request has already been consumed.
	ErrOTPConsumed = errors.New("otp already consumed")
	// ErrOTPInvalidated is returned when the request was invalidated.
	ErrOTPInvalidated = errors.New("otp invalidated")
	// ErrOTPMaxAttempts is returned when no attempts remain.
	ErrOTPMaxAttempts = errors.New("otp max attempts reached")
	// ErrOTPWrongPurpose is returned when the purpose does not match.
	ErrOTPWrongPurpose = errors.New("otp purpose mismatch")
	// ErrOTPWrongPhone is returned when the phone does not match.
	ErrOTPWrongPhone = errors.New("otp phone mismatch")
	// ErrOTPNotFound is returned when no request exists for the id.
	ErrOTPNotFound = errors.New("otp request not found")
)
