package sms

import (
	"context"
	"errors"
	"fmt"
)

// SendState describes the terminal/transient state of an OTP send attempt.
type SendState string

const (
	// SendStateQueued means the provider accepted the message for later delivery.
	SendStateQueued SendState = "queued"
	// SendStateSent means the provider handed the message to the carrier/network.
	SendStateSent SendState = "sent"
	// SendStateFailed means the provider rejected the message outright.
	SendStateFailed SendState = "failed"
	// SendStateUnknown means the outcome could not be confirmed (e.g. timeout
	// after the request was sent). Do NOT auto-resend unknown sends.
	SendStateUnknown SendState = "unknown"
)

// SendResult is the outcome of Provider.SendOTP.
type SendResult struct {
	// ProviderMessageID is the provider's own message identifier (if any).
	ProviderMessageID string
	// State is one of the SendState constants.
	State SendState
}

// VerifyRequest is the input struct for OTP verification (future slice).
type VerifyRequest struct {
	Phone     string
	Code      string
	RequestID string
}

// Provider sends a one-time password to a phone number.
type Provider interface {
	// SendOTP delivers an OTP code. A non-nil error is classified with
	// IsTransient/IsPermanent/IsUnknown; callers must not inspect the error
	// string.
	SendOTP(ctx context.Context, phone, code, requestID string) (SendResult, error)
}

type transientError struct{ err error }

func (e transientError) Error() string { return fmt.Sprintf("sms: transient: %v", e.err) }
func (e transientError) Unwrap() error { return e.err }

type permanentError struct{ err error }

func (e permanentError) Error() string { return fmt.Sprintf("sms: permanent: %v", e.err) }
func (e permanentError) Unwrap() error { return e.err }

type unknownError struct{ err error }

func (e unknownError) Error() string { return fmt.Sprintf("sms: unknown: %v", e.err) }
func (e unknownError) Unwrap() error { return e.err }

// ErrTransient wraps err and marks the failure as retryable.
func ErrTransient(err error) error { return transientError{err: err} }

// ErrPermanent wraps err and marks the failure as not retryable.
func ErrPermanent(err error) error { return permanentError{err: err} }

// ErrUnknown wraps err when the outcome could not be confirmed (timeout after
// the request was sent). Do NOT auto-resend.
func ErrUnknown(err error) error { return unknownError{err: err} }

// IsTransient reports whether err wraps a transient (retryable) failure.
func IsTransient(err error) bool {
	var t transientError
	return errors.As(err, &t)
}

// IsPermanent reports whether err wraps a permanent (not retryable) failure.
func IsPermanent(err error) bool {
	var p permanentError
	return errors.As(err, &p)
}

// IsUnknown reports whether err wraps an unconfirmed outcome (timeout after
// the request was sent). Do NOT auto-resend.
func IsUnknown(err error) bool {
	var u unknownError
	return errors.As(err, &u)
}
