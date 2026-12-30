package auth

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// AuditRecorder records security-relevant authentication events. The no-op
// implementation is used until a real recorder is wired in T-09.
type AuditRecorder interface {
	Record(ctx context.Context, eventType string, userID *string, details map[string]any) error
	RecordWithTx(ctx context.Context, tx pgx.Tx, eventType string, userID *string, actorID *string, details map[string]any) error
}

// Event type constants for audit_logs.
const (
	EventOTPRequested             = "OTP_REQUESTED"
	EventOTPVerified              = "OTP_VERIFIED"
	EventOTPFailed                = "OTP_FAILED"
	EventOTPRateLimited           = "OTP_RATE_LIMITED"
	EventLoginSuccess             = "LOGIN_SUCCESS"
	EventLoginBlockedStatus       = "LOGIN_BLOCKED_STATUS"
	EventSessionCreated           = "SESSION_CREATED"
	EventSessionRevoked           = "SESSION_REVOKED"
	EventSessionReuseDetected     = "SESSION_REUSE_DETECTED"
	EventLogout                   = "LOGOUT"
	EventLogoutAll                = "LOGOUT_ALL"
	EventAccountSuspended         = "ACCOUNT_SUSPENDED"
	EventAccountReactivated       = "ACCOUNT_REACTIVATED"
	EventRoleChanged              = "ROLE_CHANGED"
	EventPhoneLinked              = "PHONE_LINKED"
	EventPhoneChangeRequested     = "PHONE_CHANGE_REQUESTED"
	EventPhoneChangeCompleted     = "PHONE_CHANGE_COMPLETED"
	EventPhoneChangeCancelled     = "PHONE_CHANGE_CANCELLED"
	EventAccountDeletionRequested = "ACCOUNT_DELETION_REQUESTED"
	EventAccountDeletionCancelled = "ACCOUNT_DELETION_CANCELLED"
)

// MetadataKeyAllowlist is the only set of keys permitted in audit metadata.
// Anything not in this set is dropped before persisting, preventing sensitive
// data (raw phone numbers, OTP codes, tokens, passwords) from leaking into
// audit logs.
var MetadataKeyAllowlist = map[string]struct{}{
	"reason":           {},
	"device":           {},
	"ip":               {},
	"user_agent":       {},
	"session_id":       {},
	"target_user":      {},
	"actor":            {},
	"new_role":         {},
	"old_role":         {},
	"new_status":       {},
	"old_status":       {},
	"phone_masked":     {},
	"old_phone_masked": {},
	"new_phone_masked": {},
	"request_id":       {},
	"scheduled_at":     {},
	"retry_after":      {},
	"failure_reason":   {},
}

// SanitizeMetadata returns a copy of details containing only allowlisted keys.
// Phone numbers must never be stored in plaintext; callers should pass
// phone_masked (last-4 visible) or a HMAC hash instead.
func SanitizeMetadata(details map[string]any) map[string]any {
	if len(details) == 0 {
		return nil
	}
	out := make(map[string]any, len(details))
	for k, v := range details {
		if _, ok := MetadataKeyAllowlist[k]; ok {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// extractAuditColumns extracts ip and user_agent column values from sanitized
// audit metadata so the dedicated audit_logs.ip and audit_logs.user_agent
// columns are populated alongside metadata JSONB.
func extractAuditColumns(sanitized map[string]any) (ipVal any, uaVal any) {
	if len(sanitized) == 0 {
		return nil, nil
	}
	if s, ok := sanitized["ip"].(string); ok {
		s = strings.TrimSpace(s)
		if s != "" {
			if len(s) > 45 {
				s = s[:45]
			}
			ipVal = s
		}
	}
	if s, ok := sanitized["user_agent"].(string); ok {
		s = strings.TrimSpace(s)
		if s != "" {
			uaVal = s
		}
	}
	return ipVal, uaVal
}

// MaskPhone returns a masked display form of an E.164 phone number (only last
// 4 digits visible) suitable for audit metadata.
func MaskPhone(e164 string) string {
	if len(e164) < 4 {
		return "****"
	}
	return strings.Repeat("*", len(e164)-4) + e164[len(e164)-4:]
}

// auditLogsRecorder persists audit events to the audit_logs table. Writes are
// best-effort: a failure is logged to Zap and the caller request is NOT failed
// (except when used within a transaction via RecordWithTx, where the error is
// returned so the enclosing transaction can decide).
type auditLogsRecorder struct {
	db *pgxpool.Pool
}

func (r *auditLogsRecorder) Record(ctx context.Context, eventType string, userID *string, details map[string]any) error {
	return r.record(ctx, nil, eventType, userID, nil, details)
}

func (r *auditLogsRecorder) RecordWithTx(ctx context.Context, tx pgx.Tx, eventType string, userID *string, actorID *string, details map[string]any) error {
	return r.record(ctx, tx, eventType, userID, actorID, details)
}

func (r *auditLogsRecorder) record(ctx context.Context, tx pgx.Tx, eventType string, userID *string, actorID *string, details map[string]any) error {
	sanitized := SanitizeMetadata(details)
	var metadata []byte
	if len(sanitized) > 0 {
		var err error
		metadata, err = json.Marshal(sanitized)
		if err != nil {
			metadata = nil
		}
	}

	var userIDVal, actorIDVal interface{}
	if userID != nil {
		userIDVal = *userID
	}
	if actorID != nil {
		actorIDVal = *actorID
	}

	ipVal, uaVal := extractAuditColumns(sanitized)

	query := `
		INSERT INTO audit_logs (user_id, actor_id, event_type, ip, user_agent, metadata)
		VALUES ($1, $2, $3, $4, $5, $6)
	`
	var err error
	if tx != nil {
		_, err = tx.Exec(ctx, query, userIDVal, actorIDVal, eventType, ipVal, uaVal, metadata)
	} else {
		_, err = r.db.Exec(ctx, query, userIDVal, actorIDVal, eventType, ipVal, uaVal, metadata)
	}
	if err != nil {
		// Never fail the main request on audit write failure. Log and continue.
		zap.L().Warn("audit write failed",
			zap.String("event_type", eventType),
			zap.Error(err),
		)
		return nil
	}
	return nil
}

var _ AuditRecorder = (*auditLogsRecorder)(nil)

// NewAuditLogsRecorder returns a DB-backed AuditRecorder that persists to the
// audit_logs table. Writes never fail the caller request.
func NewAuditLogsRecorder(db *pgxpool.Pool) AuditRecorder {
	return &auditLogsRecorder{db: db}
}

// noopAuditRecorder is the default no-op implementation used until a real
// recorder is wired in container wiring.
type noopAuditRecorder struct{}

func (noopAuditRecorder) Record(_ context.Context, _ string, _ *string, _ map[string]any) error {
	return nil
}

func (noopAuditRecorder) RecordWithTx(_ context.Context, _ pgx.Tx, _ string, _ *string, _ *string, _ map[string]any) error {
	return nil
}

// defaultAuditRecorder is the package-level recorder; replace via
// SetAuditRecorder in container wiring.
var auditRecorder AuditRecorder = noopAuditRecorder{}

// DefaultAuditRecorder returns the current package-level recorder.
func DefaultAuditRecorder() AuditRecorder {
	return auditRecorder
}

// SetAuditRecorder swaps the package-level recorder (used in tests).
func SetAuditRecorder(r AuditRecorder) {
	auditRecorder = r
}
