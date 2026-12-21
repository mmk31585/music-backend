package reporting

import "time"

const (
	ReportTypeContent         = "CONTENT_REPORT"
	ReportTypeProductFeedback = "PRODUCT_FEEDBACK"

	ReportStatusSubmitted     = "SUBMITTED"
	ReportStatusUnderReview   = "UNDER_REVIEW"
	ReportStatusNeedsMoreInfo = "NEEDS_MORE_INFO"
	ReportStatusAccepted      = "ACCEPTED"
	ReportStatusRejected      = "REJECTED"
	ReportStatusResolved      = "RESOLVED"
	ReportStatusClosed        = "CLOSED"

	ReportPriorityLow      = "LOW"
	ReportPriorityNormal   = "NORMAL"
	ReportPriorityHigh     = "HIGH"
	ReportPriorityCritical = "CRITICAL"
)

var validStatusTransitions = map[string]map[string]bool{
	ReportStatusSubmitted: {
		ReportStatusUnderReview: true,
		ReportStatusAccepted:    true,
		ReportStatusRejected:    true,
	},
	ReportStatusUnderReview: {
		ReportStatusNeedsMoreInfo: true,
		ReportStatusAccepted:      true,
		ReportStatusRejected:      true,
	},
	ReportStatusNeedsMoreInfo: {
		ReportStatusUnderReview: true,
		ReportStatusRejected:    true,
		ReportStatusClosed:      true,
	},
	ReportStatusAccepted: {
		ReportStatusResolved: true,
		ReportStatusClosed:   true,
	},
	ReportStatusRejected: {
		ReportStatusClosed: true,
	},
	ReportStatusResolved: {
		ReportStatusClosed: true,
	},
}

// CanTransition reports whether moving from status `from` to `to` is allowed
// by the report lifecycle state machine.
func CanTransition(from, to string) bool {
	next, ok := validStatusTransitions[from]
	if !ok {
		return false
	}
	return next[to]
}

type Report struct {
	ID           string     `json:"id"`
	TrackingCode string     `json:"tracking_code"`
	UserID       *string    `json:"user_id,omitempty"`
	ReportType   string     `json:"report_type"`
	Category     string     `json:"category"`
	Subject      *string    `json:"subject,omitempty"`
	Description  string     `json:"description"`
	Status       string     `json:"status"`
	Priority     string     `json:"priority"`
	AssignedTo   *string    `json:"assigned_to,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	ResolvedAt   *time.Time `json:"resolved_at,omitempty"`
}

type ReportTarget struct {
	ID             string    `json:"id"`
	ReportID       string    `json:"report_id"`
	EntityType     string    `json:"entity_type"`
	EntityID       string    `json:"entity_id"`
	FieldName      *string   `json:"field_name,omitempty"`
	SuggestedValue *string   `json:"suggested_value,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// ReportStatusHistory represents an admin-visible status history row.
type ReportStatusHistory struct {
	ID             string    `json:"id"`
	ReportID       string    `json:"report_id"`
	PreviousStatus *string   `json:"previous_status,omitempty"`
	NewStatus      string    `json:"new_status"`
	ChangedBy      *string   `json:"changed_by,omitempty"`
	PublicNote     *string   `json:"public_note,omitempty"`
	InternalNote   *string   `json:"internal_note,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// PublicReportStatusHistory omits internal_note for user-facing endpoints.
type PublicReportStatusHistory struct {
	ID             string    `json:"id"`
	ReportID       string    `json:"report_id"`
	PreviousStatus *string   `json:"previous_status,omitempty"`
	NewStatus      string    `json:"new_status"`
	PublicNote     *string   `json:"public_note,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

type ReportDetail struct {
	Report
	Targets []ReportTarget        `json:"targets"`
	History []ReportStatusHistory `json:"history"`
}

type PublicReportDetail struct {
	Report
	Targets []ReportTarget              `json:"targets"`
	History []PublicReportStatusHistory `json:"history"`
}

type CreateContentReportRequest struct {
	EntityType     string  `json:"entity_type" binding:"required"`
	EntityID       string  `json:"entity_id" binding:"required"`
	Category       string  `json:"category" binding:"required"`
	Subject        *string `json:"subject,omitempty"`
	Description    string  `json:"description" binding:"required"`
	FieldName      *string `json:"field_name,omitempty"`
	SuggestedValue *string `json:"suggested_value,omitempty"`
}

type CreateFeedbackRequest struct {
	Area        string  `json:"area"`
	Category    string  `json:"category" binding:"required"`
	Subject     *string `json:"subject,omitempty"`
	Description string  `json:"description" binding:"required"`
	Priority    string  `json:"priority,omitempty"`
}

type UpdateReportStatusRequest struct {
	Status       string  `json:"status" binding:"required"`
	PublicNote   *string `json:"public_note,omitempty"`
	InternalNote *string `json:"internal_note,omitempty"`
}

type ListReportsFilter struct {
	Status     string
	ReportType string
	Category   string
	UserID     string
	Page       int
	PageSize   int
}

type ListReportsResponse struct {
	Items    []Report `json:"items"`
	Total    int      `json:"total"`
	Page     int      `json:"page"`
	PageSize int      `json:"page_size"`
}
