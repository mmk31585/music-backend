package auth

import "context"

// AuditRecorder records security-relevant authentication events. The no-op
// implementation is used until a real recorder is wired in T-09.
type AuditRecorder interface {
	Record(ctx context.Context, eventType string, userID *string, details map[string]any) error
}

type noopAuditRecorder struct{}

func (noopAuditRecorder) Record(_ context.Context, _ string, _ *string, _ map[string]any) error {
	return nil
}

// defaultAuditRecorder is the package-level recorder; replace via SetAuditRecorder
// in container wiring (T-09 provides the real implementation).
var auditRecorder AuditRecorder = noopAuditRecorder{}

// DefaultAuditRecorder returns the current package-level recorder (no-op by
// default; replaced in container wiring).
func DefaultAuditRecorder() AuditRecorder {
	return auditRecorder
}

// SetAuditRecorder swaps the package-level recorder (used in tests and T-09).
func SetAuditRecorder(r AuditRecorder) {
	auditRecorder = r
}
