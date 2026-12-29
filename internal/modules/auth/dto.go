package auth

import "time"

type RegisterRequest struct {
	Phone      string `json:"phone" validate:"required"`
	Username   string `json:"username" validate:"required,min=3,max=50"`
	InviteCode string `json:"inviteCode,omitempty"`
}

type LoginRequest struct {
	Phone string `json:"phone" validate:"required"`
}
type RefreshRequest struct {
	RefreshToken string `json:"refreshToken" validate:"required"`
}

type LogoutRequest struct {
	RefreshToken string `json:"refreshToken" validate:"required"`
	AccessToken  string `json:"accessToken,omitempty"`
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
	User           AuthUser             `json:"user"`
	ID             string               `json:"id,omitempty"`
	Username       string               `json:"username,omitempty"`
	DisplayName    string               `json:"display_name,omitempty"`
	AvatarURL      *string              `json:"avatar_url,omitempty"`
	Role           string               `json:"role,omitempty"`
	FollowerCount  int                  `json:"follower_count"`
	FollowingCount int                  `json:"following_count"`
	LikedCount     int                  `json:"liked_count"`
	PlaylistCount  int                  `json:"playlist_count"`
	CurrentTrack   *CurrentTrackSummary `json:"current_track,omitempty"`
}

type AdminUserItem struct {
	ID            string     `json:"id"`
	Email         string     `json:"email"`
	Phone         *string    `json:"phone,omitempty"`
	Username      string     `json:"username"`
	DisplayName   string     `json:"display_name"`
	Role          string     `json:"role"`
	Status        string     `json:"status,omitempty"`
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
	Role          *string `json:"role" validate:"omitempty,oneof=listener creator curator moderator admin"`
	IsActive      *bool   `json:"is_active"`
	EmailVerified *bool   `json:"email_verified"`
}

type AdminUpdateStatusRequest struct {
	Status string `json:"status" validate:"required,oneof=active suspended disabled deleted"`
	Reason string `json:"reason"`
}

type AdminChangeRoleRequest struct {
	Role string `json:"role" validate:"required,oneof=listener creator curator moderator admin"`
}

type SessionView struct {
	ID         string     `json:"id"`
	DeviceID   *string    `json:"deviceId,omitempty"`
	DeviceName *string    `json:"deviceName,omitempty"`
	Platform   *string    `json:"platform,omitempty"`
	IPAddress  *string    `json:"ip,omitempty"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	IsCurrent  bool       `json:"isCurrent"`
}

type RevokedSessionsResponse struct {
	Revoked int64 `json:"revoked"`
}

type PublicProfileResponse struct {
	ID             string               `json:"id"`
	Username       string               `json:"username"`
	DisplayName    string               `json:"display_name"`
	FullName       string               `json:"full_name"`
	AvatarURL      *string              `json:"avatar_url"`
	FollowerCount  int                  `json:"follower_count"`
	FollowingCount int                  `json:"following_count"`
	LikedCount     int                  `json:"liked_count"`
	PlaylistCount  int                  `json:"playlist_count"`
	CurrentTrack   *CurrentTrackSummary `json:"current_track,omitempty"`
	CreatedAt      time.Time            `json:"created_at"`
	UpdatedAt      time.Time            `json:"updated_at"`
}

type LinkPhoneRequest struct {
	Phone    string `json:"phone" validate:"required"`
	Code     string `json:"code" validate:"required,len=6"`
	DeviceID string `json:"deviceId,omitempty"`
}

// --- Audit log DTOs (T-08) ---

type AuditLogEntry struct {
	ID        string         `json:"id"`
	UserID    *string        `json:"userId,omitempty"`
	ActorID   *string        `json:"actorId,omitempty"`
	EventType string         `json:"eventType"`
	IP        string         `json:"ip,omitempty"`
	UserAgent string         `json:"userAgent,omitempty"`
	CreatedAt time.Time      `json:"createdAt"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

type AuditLogsResponse struct {
	Items    []AuditLogEntry `json:"items"`
	Total    int             `json:"total"`
	Page     int             `json:"page"`
	PageSize int             `json:"pageSize"`
}

type UpdateProfileRequest struct {
	DisplayName *string `json:"displayName"`
	Username    *string `json:"username"`
	Bio         *string `json:"bio"`
	AvatarURL   *string `json:"avatarUrl"`
	Preferences *string `json:"preferences"`
}

type ChangePasswordRequest struct {
	CurrentPassword string `json:"currentPassword" validate:"required"`
	NewPassword     string `json:"newPassword" validate:"required,min=8,max=72"`
}

// --- Phone OTP DTOs (T-06, gated by AUTH_PHONE_OTP_ENABLED) ---

type OtpRequestRequest struct {
	Phone    string `json:"phone" validate:"required"`
	DeviceID string `json:"deviceId,omitempty"`
	Purpose  string `json:"purpose,omitempty" validate:"omitempty,oneof=login reset link"`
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
	RequestID string `json:"requestId" validate:"required"`
	Code      string `json:"code" validate:"required,len=6"`
}

type OtpVerifyResponse struct {
	User                *AuthUser `json:"user,omitempty"`
	IsNewUser           bool      `json:"isNewUser"`
	RequiresCompletion  bool      `json:"requiresCompletion"`
	CompletionToken     string    `json:"completionToken,omitempty"`
	CompletionExpiresIn int64     `json:"completionExpiresIn,omitempty"`
	SessionID           string    `json:"sessionId,omitempty"`
	AccessToken         string    `json:"access_token,omitempty"`
	RefreshToken        string    `json:"refresh_token,omitempty"`
	TokenType           string    `json:"token_type,omitempty"`
	ExpiresIn           int64     `json:"expires_in,omitempty"`
}

type OtpCompleteRequest struct {
	CompletionToken string `json:"completionToken" validate:"required"`
	Username        string `json:"username" validate:"required,min=3,max=32"`
	DisplayName     string `json:"displayName,omitempty" validate:"omitempty,max=100"`
}
