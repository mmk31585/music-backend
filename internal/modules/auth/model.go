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

// Default role assigned to newly created phone-OTP users.
const UserRoleUser = "user"

type AuthSession struct {
	ID               string
	UserID           string
	RefreshTokenHash string
	UserAgent        *string
	IPAddress        *string
	ExpiresAt        time.Time
	RevokedAt        *time.Time
	CreatedAt        time.Time
}

type ListUsersParams struct {
	Page      int
	PageSize  int
	SortBy    string
	SortOrder string
	Search    string
}

type AuthUser struct {
	ID        string  `json:"id"`
	Phone     string  `json:"phone"`
	Username  string  `json:"username"`
	AvatarURL *string `json:"avatarUrl,omitempty"`
	Role      string  `json:"role"`
}
