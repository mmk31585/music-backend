package auth

import "time"

type User struct {
	ID              string
	Email           string
	Username        string
	DisplayName     string
	PasswordHash    string
	AvatarURL       *string
	Role            string
	IsActive        bool
	EmailVerifiedAt *time.Time
	Phone           *string
	PhoneVerifiedAt *time.Time
	Status          string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// UserStatus values for users.status.
const (
	UserStatusActive    = "active"
	UserStatusSuspended = "suspended"
	UserStatusDisabled  = "disabled"
	UserStatusDeleted   = "deleted"
)

// RBAC role slugs matching migrations/000060_rbac_system.sql.
const (
	UserRoleListener  = "listener"
	UserRoleCreator   = "creator"
	UserRoleCurator   = "curator"
	UserRoleModerator = "moderator"
	UserRoleAdmin     = "admin"

	// UserRoleUser is kept as an alias for the default role assigned to newly
	// created phone-OTP users so it matches the RBAC roles table ("listener").
	UserRoleUser = UserRoleListener
)

// IsValidRole reports whether role is one of the seeded RBAC system roles.
func IsValidRole(role string) bool {
	switch role {
	case UserRoleListener, UserRoleCreator, UserRoleCurator, UserRoleModerator, UserRoleAdmin:
		return true
	default:
		return false
	}
}

// SessionStatus values for auth_sessions lifecycle.
const (
	SessionStatusActive   = "active"
	SessionStatusRevoked  = "revoked"
	SessionStatusExpired  = "expired"
	SessionStatusReplaced = "replaced" // superseded by a rotated successor
)

// Default max active sessions per user (configurable via AUTH_MAX_ACTIVE_SESSIONS).
const MaxActiveSessionsDefault = 5

type AuthSession struct {
	ID               string
	UserID           string
	RefreshTokenHash string
	UserAgent        *string
	IPAddress        *string
	MaskedIP         *string
	DeviceID         *string
	DeviceName       *string
	Platform         *string
	ExpiresAt        time.Time
	LastUsedAt       *time.Time
	RevokedAt        *time.Time
	RevokedReason    *string
	CreatedAt        time.Time

	TokenFamilyID *string
	ReplacedBy    *string
}

type ListUsersParams struct {
	Page      int
	PageSize  int
	SortBy    string
	SortOrder string
	Search    string
	Role      string
	IsActive  *bool
}

type CurrentTrackSummary struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	ArtistID   *string   `json:"artist_id,omitempty"`
	ArtistName *string   `json:"artist_name,omitempty"`
	CoverURL   *string   `json:"cover_url,omitempty"`
	CoverKey   *string   `json:"-"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type UserProfileStats struct {
	FollowerCount  int                  `json:"follower_count"`
	FollowingCount int                  `json:"following_count"`
	LikedCount     int                  `json:"liked_count"`
	PlaylistCount  int                  `json:"playlist_count"`
	CurrentTrack   *CurrentTrackSummary `json:"current_track,omitempty"`
}

type AuthUser struct {
	ID             string               `json:"id"`
	Phone          string               `json:"phone"`
	Username       string               `json:"username"`
	DisplayName    string               `json:"displayName,omitempty"`
	DisplayNameSN  string               `json:"display_name,omitempty"`
	AvatarURL      *string              `json:"avatarUrl,omitempty"`
	AvatarURLSN    *string              `json:"avatar_url,omitempty"`
	Role           string               `json:"role"`
	FollowerCount  int                  `json:"follower_count"`
	FollowingCount int                  `json:"following_count"`
	LikedCount     int                  `json:"liked_count"`
	PlaylistCount  int                  `json:"playlist_count"`
	CurrentTrack   *CurrentTrackSummary `json:"current_track,omitempty"`
}
