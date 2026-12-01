package auth

import "time"

type RegisterRequest struct {
	Email       string `json:"email" validate:"required,email,max=255"`
	Username    string `json:"username" validate:"required,min=3,max=50"`
	DisplayName string `json:"displayName" validate:"required,min=2,max=100"`
	Password    string `json:"password" validate:"required,min=8,max=72"`
}

type LoginRequest struct {
	Email    string `json:"email" validate:"required,email"`
	Password string `json:"password" validate:"required"`
}
type RefreshRequest struct {
	RefreshToken string `json:"refreshToken" validate:"required"`
}

type LogoutRequest struct {
	RefreshToken string `json:"refreshToken" validate:"required"`
	AccessToken  string `json:"accessToken" validate:"required"`
}

type ForgotPasswordRequest struct {
	Email string `json:"email" validate:"required,email"`
}

type AuthResponse struct {
	User         AuthUser `json:"user"`
	AccessToken  string   `json:"access_token"`
	RefreshToken string   `json:"refresh_token"`
	TokenType    string   `json:"token_type"`
	ExpiresIn    int64    `json:"expires_in"`
}

type MeResponse struct {
	User AuthUser `json:"user"`
}

type AdminUserItem struct {
	ID            string     `json:"id"`
	Email         string     `json:"email"`
	Username      string     `json:"username"`
	DisplayName   string     `json:"display_name"`
	Role          string     `json:"role"`
	IsActive      bool       `json:"is_active"`
	EmailVerified bool       `json:"email_verified"`
	AvatarURL     *string    `json:"avatar_url,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     *time.Time `json:"updated_at,omitempty"`
}

type AdminListUsersResponse struct {
	Items    []AdminUserItem `json:"items"`
	Total    int             `json:"total"`
	Page     int             `json:"page"`
	PageSize int             `json:"page_size"`
}

type AdminUpdateUserRequest struct {
	Role          *string `json:"role"`
	IsActive      *bool   `json:"is_active"`
	EmailVerified *bool   `json:"email_verified"`
}

type AdminUpdateStatusRequest struct {
	Status string `json:"status" validate:"required,oneof=active suspended disabled deleted"`
	Reason string `json:"reason"`
}

type AdminChangeRoleRequest struct {
	Role string `json:"role" validate:"required"`
}

type LinkPhoneRequest struct {
	Phone    string `json:"phone" validate:"required"`
	Code     string `json:"code" validate:"required,len=6"`
	DeviceID string `json:"deviceId,omitempty"`
}

// --- Audit log DTOs (T-08) ---

type AuditLogEntry struct {
	ID        string     `json:"id"`
	UserID    *string    `json:"userId,omitempty"`
	ActorID   *string    `json:"actorId,omitempty"`
	EventType string     `json:"eventType"`
	IP        string     `json:"ip,omitempty"`
	UserAgent string     `json:"userAgent,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

type AuditLogsResponse struct {
	Items  []AuditLogEntry `json:"items"`
	Total  int             `json:"total"`
	Page   int             `json:"page"`
	PageSize int           `json:"pageSize"`
}

type UpdateProfileRequest struct {
	DisplayName *string `json:"displayName"`
	Username    *string `json:"username"`
	Bio         *string `json:"bio"`
	Location    *string `json:"location"`
	Website     *string `json:"website"`
	Preferences *string `json:"preferences"`
}

type ChangePasswordRequest struct {
	CurrentPassword string `json:"currentPassword" validate:"required"`
	NewPassword     string `json:"newPassword" validate:"required,min=8,max=72"`
}

// --- Phone OTP DTOs (T-06, gated by AUTH_PHONE_OTP_ENABLED) ---

type OtpRequestRequest struct {
	Phone      string `json:"phone" validate:"required"`
	DeviceID   string `json:"deviceId,omitempty"`
	Purpose    string `json:"purpose,omitempty" validate:"omitempty,len=5,oneof=login reset"`
	InviteCode string `json:"inviteCode,omitempty"`
}

type OtpRequestResult struct {
	RequestID   string `json:"requestId"`
	ExpiresIn   int64  `json:"expiresIn"`
	ResendAfter int64  `json:"resendAfter"`
}

type OtpResendRequest struct {
	RequestID string `json:"requestId" validate:"required"`
	DeviceID  string `json:"deviceId,omitempty"`
}

type OtpVerifyRequest struct {
	RequestID  string `json:"requestId" validate:"required"`
	Code       string `json:"code" validate:"required,len=6"`
	InviteCode string `json:"inviteCode,omitempty"`
}

type OtpResponse struct {
	RequestID   string `json:"requestId"`
	ExpiresIn   int64  `json:"expiresIn"`
	ResendAfter int64  `json:"resendAfter"`
}

type OtpVerifyResponse struct {
	User         AuthUser `json:"user"`
	IsNewUser    bool     `json:"isNewUser"`
	SessionID    string   `json:"sessionId"`
	AccessToken  string   `json:"access_token"`
	RefreshToken string   `json:"refresh_token"`
	TokenType    string   `json:"token_type"`
	ExpiresIn    int64    `json:"expires_in"`
}
