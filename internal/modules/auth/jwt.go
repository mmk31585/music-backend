package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"net/http"

	apperrors "github.com/mmk31585/music-backend/internal/common/errors"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	// DefaultCompletionTTL is how long a new user has to pick a username after
	// verifying their phone OTP.
	DefaultCompletionTTL = 10 * time.Minute
	completionPurpose    = "otp_complete"
)

type TokenManager struct {
	accessSecret     []byte
	refreshSecret    []byte
	completionSecret []byte
	accessTTL        time.Duration
	refreshTTL       time.Duration
	completionTTL    time.Duration
	rdb              redis.UniversalClient
}

func NewTokenManager(accessSecret, refreshSecret string, accessTTL, refreshTTL time.Duration) *TokenManager {
	// Derive a domain-separated signing key for OTP completion tokens so an
	// access or refresh token can never be replayed as a completion token and
	// vice-versa.
	h := sha256.New()
	h.Write([]byte("otp_complete:"))
	h.Write([]byte(accessSecret))
	completionSecret := h.Sum(nil)

	return &TokenManager{
		accessSecret:     []byte(accessSecret),
		refreshSecret:    []byte(refreshSecret),
		completionSecret: completionSecret,
		accessTTL:        accessTTL,
		refreshTTL:       refreshTTL,
		completionTTL:    DefaultCompletionTTL,
	}
}

// WithRedis wires a Redis client so access tokens can be invalidated on logout
// via a JTI blocklist.
func (m *TokenManager) WithRedis(rdb redis.UniversalClient) *TokenManager {
	m.rdb = rdb
	return m
}

// BlockJTI adds a token JTI to the blocklist until the token's natural expiry.
func (m *TokenManager) BlockJTI(ctx context.Context, jti string, ttl time.Duration) error {
	if m.rdb == nil {
		return nil
	}
	return m.rdb.Set(ctx, "jwt:blocklist:"+jti, "1", ttl).Err()
}

// IsBlocked reports whether a JTI is present in the blocklist.
func (m *TokenManager) IsBlocked(ctx context.Context, jti string) (bool, error) {
	if m.rdb == nil {
		return false, nil
	}
	n, err := m.rdb.Exists(ctx, "jwt:blocklist:"+jti).Result()
	return n > 0, err
}

// MarkSessionRevoked records a revoked session ID in Redis so HTTP middleware
// and WebSocket handlers can reject access tokens immediately without hitting
// Postgres on every request. Defaults to accessTTL when ttl <= 0.
func (m *TokenManager) MarkSessionRevoked(ctx context.Context, sessionID string, ttl time.Duration) error {
	if m.rdb == nil || sessionID == "" {
		return nil
	}
	if ttl <= 0 {
		ttl = m.accessTTL
	}
	if ttl <= 0 {
		return nil
	}
	return m.rdb.Set(ctx, "session:revoked:"+sessionID, "1", ttl).Err()
}

// IsSessionRevoked reports whether a session ID is present in the Redis
// revoked-session set.
func (m *TokenManager) IsSessionRevoked(ctx context.Context, sessionID string) (bool, error) {
	if m.rdb == nil || sessionID == "" {
		return false, nil
	}
	n, err := m.rdb.Exists(ctx, "session:revoked:"+sessionID).Result()
	return n > 0, err
}

// IncrementCompletionAttempts increments the failed attempt counter for an OTP
// completion token JTI (e.g., repeated USERNAME_TAKEN or INVALID_USERNAME
// retries) so a single completionToken cannot be abused to probe usernames.
func (m *TokenManager) IncrementCompletionAttempts(ctx context.Context, jti string, ttl time.Duration) (int64, error) {
	if m.rdb == nil || jti == "" {
		return 0, nil
	}
	if ttl <= 0 {
		ttl = m.completionTTL
	}
	key := "otp:complete:attempts:" + jti
	n, err := m.rdb.Incr(ctx, key).Result()
	if err != nil {
		return 0, err
	}
	if n == 1 && ttl > 0 {
		_ = m.rdb.Expire(ctx, key, ttl).Err()
	}
	return n, nil
}

// AccessTTL returns the access token TTL.
func (m *TokenManager) AccessTTL() time.Duration { return m.accessTTL }

// RefreshTTL returns the refresh token TTL.
func (m *TokenManager) RefreshTTL() time.Duration { return m.refreshTTL }

// CompletionTTL returns the OTP signup completion token TTL.
func (m *TokenManager) CompletionTTL() time.Duration { return m.completionTTL }

// WithCompletionTTL overrides the completion token TTL (useful in tests).
func (m *TokenManager) WithCompletionTTL(ttl time.Duration) *TokenManager {
	if ttl > 0 {
		m.completionTTL = ttl
	}
	return m
}

// IsCompletionJTIConsumed reports whether a completion token JTI has already
// been redeemed.
func (m *TokenManager) IsCompletionJTIConsumed(ctx context.Context, jti string) (bool, error) {
	if m.rdb == nil || jti == "" {
		return false, nil
	}
	n, err := m.rdb.Exists(ctx, "otp:complete:used:"+jti).Result()
	return n > 0, err
}

// MarkCompletionJTIConsumed records a completion token JTI as redeemed for the
// remainder of its lifetime so it cannot be replayed.
func (m *TokenManager) MarkCompletionJTIConsumed(ctx context.Context, jti string, ttl time.Duration) error {
	if m.rdb == nil || jti == "" || ttl <= 0 {
		return nil
	}
	return m.rdb.Set(ctx, "otp:complete:used:"+jti, "1", ttl).Err()
}

// CacheGraceRefreshToken briefly caches the rotated successor refresh token
// under the old session ID so concurrent tabs racing within the grace window
// receive the real persisted successor token instead of an unpersisted one.
func (m *TokenManager) CacheGraceRefreshToken(ctx context.Context, oldSessionID, newRefreshToken string, ttl time.Duration) error {
	if m.rdb == nil || oldSessionID == "" || newRefreshToken == "" || ttl <= 0 {
		return nil
	}
	return m.rdb.Set(ctx, "auth:refresh:grace:"+oldSessionID, newRefreshToken, ttl).Err()
}

// GetGraceRefreshToken retrieves the cached successor refresh token for a
// recently rotated session within the grace window.
func (m *TokenManager) GetGraceRefreshToken(ctx context.Context, oldSessionID string) (string, bool, error) {
	if m.rdb == nil || oldSessionID == "" {
		return "", false, nil
	}
	val, err := m.rdb.Get(ctx, "auth:refresh:grace:"+oldSessionID).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, val != "", nil
}

// CompletionClaims binds a short-lived signup completion token to a verified
// E.164 phone number and OTP request ID.
type CompletionClaims struct {
	Phone     string `json:"phone"`
	RequestID string `json:"reqId"`
	Purpose   string `json:"purpose"`
	jwt.RegisteredClaims
}

// GenerateCompletionToken mints a short-lived signed token proving that phone
// was verified via requestID, allowing the caller to complete registration
// with a chosen username.
func (m *TokenManager) GenerateCompletionToken(phone, requestID string) (string, time.Time, error) {
	now := time.Now()
	expiresAt := now.Add(m.completionTTL)

	claims := CompletionClaims{
		Phone:     phone,
		RequestID: requestID,
		Purpose:   completionPurpose,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			Subject:   phone,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(m.completionSecret)
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, expiresAt, nil
}

// ParseCompletionToken validates a signup completion token's signature,
// purpose, and expiry.
func (m *TokenManager) ParseCompletionToken(tokenString string) (*CompletionClaims, error) {
	claims := &CompletionClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return m.completionSecret, nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return nil, ErrCompletionTokenExpired()
		}
		return nil, ErrCompletionTokenInvalid()
	}
	if !token.Valid || claims.Purpose != completionPurpose || claims.Phone == "" || claims.ID == "" {
		return nil, ErrCompletionTokenInvalid()
	}
	return claims, nil
}

type Claims struct {
	UserID    string `json:"userId"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	SessionID string `json:"sid"`
	jwt.RegisteredClaims
}

func (m *TokenManager) GenerateAccessToken(user User, sessionID string) (string, time.Time, error) {
	now := time.Now()
	expiresAt := now.Add(m.accessTTL)

	claims := Claims{
		UserID:    user.ID,
		Email:     user.Email,
		Role:      user.Role,
		SessionID: sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			Subject:   user.ID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(m.accessSecret)
	if err != nil {
		return "", time.Time{}, err
	}

	return signed, expiresAt, nil
}

func (m *TokenManager) GenerateRefreshToken(user User) (string, time.Time, error) {
	now := time.Now()
	expiresAt := now.Add(m.refreshTTL)

	claims := Claims{
		UserID: user.ID,
		Email:  user.Email,
		Role:   user.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			Subject:   user.ID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(m.refreshSecret)
	if err != nil {
		return "", time.Time{}, err
	}

	return signed, expiresAt, nil
}

func (m *TokenManager) ParseAccessToken(tokenString string) (*Claims, error) {
	return m.parse(tokenString, m.accessSecret)
}

func (m *TokenManager) ParseRefreshToken(tokenString string) (*Claims, error) {
	return m.parse(tokenString, m.refreshSecret)
}

func (m *TokenManager) parse(tokenString string, secret []byte) (*Claims, error) {
	claims := &Claims{}

	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return secret, nil
	}, jwt.WithValidMethods([]string{"HS256"}))

	if err != nil {
		return nil, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid or expired token", nil)
	}

	if !token.Valid {
		return nil, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid token", nil)
	}

	return claims, nil
}
