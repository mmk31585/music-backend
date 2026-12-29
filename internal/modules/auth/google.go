package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/platform/events"
	"go.uber.org/zap"
)

const (
	AuthProviderGoogle = "google"
	AuthProviderPhone  = "phone"

	googleCertsURL = "https://www.googleapis.com/oauth2/v3/certs"
	googleCertTTL  = time.Hour
)

var (
	googleUsernameSanitizer = regexp.MustCompile(`[^a-z0-9._-]+`)
)

// GoogleIdentity holds verified claims extracted from a Google ID token.
type GoogleIdentity struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	Picture       string
}

// GoogleLoginRequest is the payload for POST /auth/google.
type GoogleLoginRequest struct {
	IDToken string `json:"id_token" validate:"required"`
}

// GoogleAuthResponse matches the auth envelope while flagging new accounts.
type GoogleAuthResponse struct {
	User         AuthUser `json:"user"`
	IsNewUser    bool     `json:"isNewUser"`
	AccessToken  string   `json:"access_token"`
	RefreshToken string   `json:"refresh_token"`
	TokenType    string   `json:"token_type"`
	ExpiresIn    int64    `json:"expires_in"`
}

// AuthProviderView describes one linked authentication method on the account.
type AuthProviderView struct {
	Provider      string     `json:"provider"`
	Email         *string    `json:"email,omitempty"`
	PhoneMasked   *string    `json:"phoneMasked,omitempty"`
	EmailVerified bool       `json:"emailVerified,omitempty"`
	LinkedAt      *time.Time `json:"linkedAt,omitempty"`
}

// GoogleTokenVerifier validates a raw Google ID token and returns identity claims.
type GoogleTokenVerifier func(ctx context.Context, rawToken string) (*GoogleIdentity, error)

// GoogleAuthRepository defines the persistence operations for Google OAuth.
// Kept separate from RepositoryInterface so existing auth mocks remain unchanged.
type GoogleAuthRepository interface {
	FindUserByAuthProvider(ctx context.Context, provider, providerUserID string) (User, error)
	CreateUserWithGoogle(ctx context.Context, identity GoogleIdentity, username string) (User, error)
	ListAuthProviders(ctx context.Context, userID string) ([]AuthProviderView, error)
	LinkGoogleProvider(ctx context.Context, userID string, identity GoogleIdentity) error
	UnlinkGoogleProvider(ctx context.Context, userID string) error
}

// GoogleAuthServiceInterface is implemented by *GoogleAuthService.
type GoogleAuthServiceInterface interface {
	LoginWithGoogle(ctx context.Context, idToken, userAgent, ipAddress string) (*GoogleAuthResponse, error)
	ListProviders(ctx context.Context, userID string) ([]AuthProviderView, error)
	LinkGoogle(ctx context.Context, userID, idToken string) error
	UnlinkGoogle(ctx context.Context, userID string) error
}

// GoogleJWKSVerifier verifies Google RS256 ID tokens against Google's public JWKS
// endpoint with in-memory caching. Zero external SDK dependencies.
type GoogleJWKSVerifier struct {
	clientID   string
	certsURL   string
	httpClient *http.Client

	mu        sync.RWMutex
	keys      map[string]*rsa.PublicKey
	expiresAt time.Time
}

type googleJWKS struct {
	Keys []googleJWK `json:"keys"`
}

type googleJWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

func NewGoogleJWKSVerifier(clientID string) *GoogleJWKSVerifier {
	return &GoogleJWKSVerifier{
		clientID:   strings.TrimSpace(clientID),
		certsURL:   googleCertsURL,
		httpClient: &http.Client{Timeout: 8 * time.Second},
		keys:       make(map[string]*rsa.PublicKey),
	}
}

func (v *GoogleJWKSVerifier) Verify(ctx context.Context, rawToken string) (*GoogleIdentity, error) {
	if v.clientID == "" {
		return nil, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "Google login is not configured on this server", nil)
	}
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "missing google id token", nil)
	}

	claims := jwt.MapClaims{}
	parsed, err := jwt.ParseWithClaims(
		rawToken,
		claims,
		func(token *jwt.Token) (any, error) {
			if token.Method.Alg() != jwt.SigningMethodRS256.Alg() {
				return nil, fmt.Errorf("unexpected signing method: %s", token.Method.Alg())
			}
			kid, _ := token.Header["kid"].(string)
			if kid == "" {
				return nil, errors.New("missing kid header")
			}
			return v.publicKey(ctx, kid)
		},
		jwt.WithAudience(v.clientID),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(30*time.Second),
	)
	if err != nil || !parsed.Valid {
		return nil, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid google token", nil)
	}

	iss, _ := claims["iss"].(string)
	if iss != "https://accounts.google.com" && iss != "accounts.google.com" {
		return nil, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid google token issuer", nil)
	}

	sub, _ := claims["sub"].(string)
	email, _ := claims["email"].(string)
	name, _ := claims["name"].(string)
	picture, _ := claims["picture"].(string)
	verified, _ := claims["email_verified"].(bool)

	if strings.TrimSpace(sub) == "" || strings.TrimSpace(email) == "" || !verified {
		return nil, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid google identity", nil)
	}

	return &GoogleIdentity{
		Subject:       strings.TrimSpace(sub),
		Email:         strings.ToLower(strings.TrimSpace(email)),
		EmailVerified: verified,
		Name:          strings.TrimSpace(name),
		Picture:       strings.TrimSpace(picture),
	}, nil
}

func (v *GoogleJWKSVerifier) publicKey(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.RLock()
	key, ok := v.keys[kid]
	fresh := time.Now().Before(v.expiresAt)
	v.mu.RUnlock()
	if ok && fresh {
		return key, nil
	}

	if err := v.refreshKeys(ctx); err != nil {
		return nil, err
	}

	v.mu.RLock()
	defer v.mu.RUnlock()
	key, ok = v.keys[kid]
	if !ok {
		return nil, fmt.Errorf("google jwk kid %q not found", kid)
	}
	return key, nil
}

func (v *GoogleJWKSVerifier) refreshKeys(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.certsURL, nil)
	if err != nil {
		return err
	}
	resp, err := v.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("fetch google certs: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("google certs returned status %d", resp.StatusCode)
	}

	var jwks googleJWKS
	if err := json.NewDecoder(resp.Body).Decode(&jwks); err != nil {
		return fmt.Errorf("decode google certs: %w", err)
	}

	next := make(map[string]*rsa.PublicKey, len(jwks.Keys))
	for _, k := range jwks.Keys {
		if k.Kty != "RSA" || k.Kid == "" || k.N == "" || k.E == "" {
			continue
		}
		pub, perr := parseRSAPublicKey(k.N, k.E)
		if perr != nil {
			continue
		}
		next[k.Kid] = pub
	}
	if len(next) == 0 {
		return errors.New("no valid google rsa keys returned")
	}

	v.mu.Lock()
	v.keys = next
	v.expiresAt = time.Now().Add(googleCertTTL)
	v.mu.Unlock()
	return nil
}

func parseRSAPublicKey(nStr, eStr string) (*rsa.PublicKey, error) {
	nBytes, err := base64.RawURLEncoding.DecodeString(nStr)
	if err != nil {
		return nil, err
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(eStr)
	if err != nil {
		return nil, err
	}
	var eInt int
	for _, b := range eBytes {
		eInt = eInt<<8 + int(b)
	}
	if eInt <= 0 {
		return nil, errors.New("invalid rsa exponent")
	}
	return &rsa.PublicKey{
		N: new(big.Int).SetBytes(nBytes),
		E: eInt,
	}, nil
}

// GoogleAuthService orchestrates Google ID token login and provider linking.
type GoogleAuthService struct {
	authService *Service
	authRepo    RepositoryInterface
	googleRepo  GoogleAuthRepository
	verify      GoogleTokenVerifier
	publisher   events.Publisher
	configured  bool
}

func NewGoogleAuthService(
	authService *Service,
	authRepo RepositoryInterface,
	googleRepo GoogleAuthRepository,
	clientID string,
	publisher events.Publisher,
) *GoogleAuthService {
	verifier := NewGoogleJWKSVerifier(clientID)
	return &GoogleAuthService{
		authService: authService,
		authRepo:    authRepo,
		googleRepo:  googleRepo,
		verify:      verifier.Verify,
		publisher:   publisher,
		configured:  strings.TrimSpace(clientID) != "",
	}
}

func NewGoogleAuthServiceWithVerifier(
	authService *Service,
	authRepo RepositoryInterface,
	googleRepo GoogleAuthRepository,
	verify GoogleTokenVerifier,
	publisher events.Publisher,
) *GoogleAuthService {
	return &GoogleAuthService{
		authService: authService,
		authRepo:    authRepo,
		googleRepo:  googleRepo,
		verify:      verify,
		publisher:   publisher,
		configured:  true,
	}
}

type googleProfileSyncRepo interface {
	BackfillUserProfileFromGoogle(ctx context.Context, userID string, identity GoogleIdentity) (User, error)
}

func (s *GoogleAuthService) LoginWithGoogle(ctx context.Context, idToken, userAgent, ipAddress string) (*GoogleAuthResponse, error) {
	if !s.configured || s.verify == nil {
		return nil, apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "Google login is not configured", nil)
	}

	identity, err := s.verify(ctx, idToken)
	if err != nil {
		return nil, err
	}

	isNewUser := false
	user, err := s.googleRepo.FindUserByAuthProvider(ctx, AuthProviderGoogle, identity.Subject)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}

		// Create a brand new MUSE user + Google provider link atomically.
		// Never auto-merge an existing Phone OTP account by email.
		user, err = s.createUserWithUniqueUsername(ctx, *identity)
		if err != nil {
			return nil, err
		}
		isNewUser = true

		if s.publisher != nil {
			if uid, perr := uuid.Parse(user.ID); perr == nil {
				if pubErr := s.publisher.Publish(ctx, events.UserRegisteredEvent{
					BaseEvent: events.NewBaseEvent(),
					UserID:    uid,
				}); pubErr != nil {
					zap.L().Warn("failed to publish user.registered event for google signup", zap.Error(pubErr))
				}
			}
		}
	} else if syncRepo, ok := s.googleRepo.(googleProfileSyncRepo); ok {
		// Backfill Google picture/name only when the user does not have a custom avatar
		// or display name yet. Never overwrite existing custom profile fields.
		if updated, uerr := syncRepo.BackfillUserProfileFromGoogle(ctx, user.ID, *identity); uerr == nil {
			user = updated
		}
	}

	if !user.IsActive {
		return nil, apperrors.New(http.StatusForbidden, apperrors.CodeForbidden, "user account is disabled", nil)
	}
	switch user.Status {
	case UserStatusSuspended:
		return nil, ErrAccountSuspended()
	case UserStatusDisabled, UserStatusDeleted:
		return nil, ErrAccountDisabled()
	}

	authResp, err := s.authService.createAuthResponse(ctx, s.authRepo, user, userAgent, ipAddress, "")
	if err != nil {
		return nil, err
	}

	return &GoogleAuthResponse{
		User:         authResp.User,
		IsNewUser:    isNewUser,
		AccessToken:  authResp.AccessToken,
		RefreshToken: authResp.RefreshToken,
		TokenType:    authResp.TokenType,
		ExpiresIn:    authResp.ExpiresIn,
	}, nil
}

func (s *GoogleAuthService) createUserWithUniqueUsername(ctx context.Context, identity GoogleIdentity) (User, error) {
	base := deriveUsernameFromGoogle(identity)
	for attempt := 0; attempt < 5; attempt++ {
		candidate := base
		if attempt > 0 {
			candidate = appendShortSuffix(base)
		}
		user, err := s.googleRepo.CreateUserWithGoogle(ctx, identity, candidate)
		if err == nil {
			return user, nil
		}
		if !isUsernameConflict(err) {
			return User{}, err
		}
	}
	return s.googleRepo.CreateUserWithGoogle(ctx, identity, "user_"+randomHex(6))
}

func (s *GoogleAuthService) ListProviders(ctx context.Context, userID string) ([]AuthProviderView, error) {
	return s.googleRepo.ListAuthProviders(ctx, userID)
}

func (s *GoogleAuthService) LinkGoogle(ctx context.Context, userID, idToken string) error {
	if !s.configured || s.verify == nil {
		return apperrors.New(http.StatusServiceUnavailable, apperrors.CodeInternal, "Google login is not configured", nil)
	}

	identity, err := s.verify(ctx, idToken)
	if err != nil {
		return err
	}

	return s.googleRepo.LinkGoogleProvider(ctx, userID, *identity)
}

func (s *GoogleAuthService) UnlinkGoogle(ctx context.Context, userID string) error {
	return s.googleRepo.UnlinkGoogleProvider(ctx, userID)
}

func deriveUsernameFromGoogle(identity GoogleIdentity) string {
	local := identity.Email
	if idx := strings.IndexByte(local, '@'); idx > 0 {
		local = local[:idx]
	}
	cleaned := googleUsernameSanitizer.ReplaceAllString(strings.ToLower(strings.TrimSpace(local)), "_")
	cleaned = strings.Trim(cleaned, "._-")
	if len(cleaned) < 3 {
		cleaned = "user_" + randomHex(4)
	}
	if len(cleaned) > 24 {
		cleaned = cleaned[:24]
	}
	return cleaned
}

func appendShortSuffix(base string) string {
	if len(base) > 19 {
		base = base[:19]
	}
	return base + "_" + randomHex(2)
}

func randomHex(numBytes int) string {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano()%100000)
	}
	return hex.EncodeToString(b)
}

func isUsernameConflict(err error) bool {
	var appErr *apperrors.AppError
	if errors.As(err, &appErr) {
		return appErr.Code == "USERNAME_TAKEN"
	}
	return false
}

// ---------- Repository methods for Google OAuth ----------

func (r *Repository) FindUserByAuthProvider(ctx context.Context, provider, providerUserID string) (User, error) {
	query := `
		SELECT u.id, u.email, u.username, u.display_name, u.password_hash, u.avatar_url, u.role, u.is_active,
		       u.email_verified_at, u.phone, u.phone_verified_at, u.status, u.created_at, u.updated_at
		FROM user_auth_providers p
		INNER JOIN users u ON u.id = p.user_id
		WHERE p.provider = $1 AND p.provider_user_id = $2
		LIMIT 1
	`
	return r.scanUser(r.db.QueryRow(ctx, query, provider, providerUserID))
}

func (r *Repository) CreateUserWithGoogle(ctx context.Context, identity GoogleIdentity, username string) (User, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	displayName := strings.TrimSpace(identity.Name)
	if displayName == "" {
		displayName = username
	}
	var avatarPtr *string
	if pic := strings.TrimSpace(identity.Picture); strings.HasPrefix(pic, "https://") || strings.HasPrefix(pic, "http://") {
		avatarPtr = &pic
	}

	var emailPtr *string
	if e := strings.ToLower(strings.TrimSpace(identity.Email)); e != "" {
		emailPtr = &e
	}

	userQuery := `
		INSERT INTO users (email, username, display_name, password_hash, avatar_url, email_verified_at, status, role)
		VALUES ($1, $2, $3, NULL, $4, NOW(), 'active', $5)
		RETURNING id, email, username, display_name, password_hash, avatar_url, role, is_active,
		          email_verified_at, phone, phone_verified_at, status, created_at, updated_at
	`
	user, err := r.scanUser(tx.QueryRow(ctx, userQuery, emailPtr, username, displayName, avatarPtr, UserRoleListener))
	if err != nil {
		if isUniqueViolation(err) {
			constraint := uniqueViolationConstraint(err)
			if strings.Contains(constraint, "username") {
				return User{}, ErrUsernameTaken()
			}
			if strings.Contains(constraint, "email") {
				// Do NOT auto-merge by email — ask the user to log in via their existing method and link Google.
				return User{}, apperrors.New(
					http.StatusConflict,
					apperrors.CodeConflict,
					"An account with this email already exists. Please sign in with your existing method and link Google from settings.",
					nil,
				)
			}
		}
		return User{}, err
	}

	linkQuery := `
		INSERT INTO user_auth_providers (user_id, provider, provider_user_id, email, email_verified)
		VALUES ($1, $2, $3, $4, $5)
	`
	if _, err := tx.Exec(ctx, linkQuery, user.ID, AuthProviderGoogle, identity.Subject, emailPtr, identity.EmailVerified); err != nil {
		if isUniqueViolation(err) {
			return User{}, apperrors.New(http.StatusConflict, apperrors.CodeConflict, "google account is already linked", nil)
		}
		return User{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return User{}, err
	}
	return user, nil
}

// BackfillUserProfileFromGoogle fills in missing avatar_url or placeholder
// display_name from verified Google claims without overwriting custom values.
func (r *Repository) BackfillUserProfileFromGoogle(ctx context.Context, userID string, identity GoogleIdentity) (User, error) {
	pic := strings.TrimSpace(identity.Picture)
	if !strings.HasPrefix(pic, "https://") && !strings.HasPrefix(pic, "http://") {
		pic = ""
	}
	name := strings.TrimSpace(identity.Name)
	if pic == "" && name == "" {
		return r.FindUserByID(ctx, userID)
	}

	query := `
		UPDATE users
		SET
			avatar_url = CASE
				WHEN (avatar_url IS NULL OR BTRIM(avatar_url) = '') AND $2 <> '' THEN $2
				ELSE avatar_url
			END,
			display_name = CASE
				WHEN (display_name IS NULL OR BTRIM(display_name) = '' OR display_name = username) AND $3 <> '' THEN $3
				ELSE display_name
			END,
			updated_at = NOW()
		WHERE id = $1
		  AND (
			((avatar_url IS NULL OR BTRIM(avatar_url) = '') AND $2 <> '')
			OR ((display_name IS NULL OR BTRIM(display_name) = '' OR display_name = username) AND $3 <> '')
		  )
		RETURNING id, email, username, display_name, password_hash, avatar_url, role, is_active,
		          email_verified_at, phone, phone_verified_at, status, created_at, updated_at
	`
	updated, err := r.scanUser(r.db.QueryRow(ctx, query, userID, pic, name))
	if errors.Is(err, pgx.ErrNoRows) {
		return r.FindUserByID(ctx, userID)
	}
	return updated, err
}

func (r *Repository) ListAuthProviders(ctx context.Context, userID string) ([]AuthProviderView, error) {
	providers := make([]AuthProviderView, 0, 2)

	var phone *string
	var phoneVerifiedAt *time.Time
	err := r.db.QueryRow(ctx, `SELECT phone, phone_verified_at FROM users WHERE id = $1`, userID).Scan(&phone, &phoneVerifiedAt)
	if err != nil {
		return nil, err
	}
	if phone != nil && strings.TrimSpace(*phone) != "" {
		masked := maskPhone(*phone)
		providers = append(providers, AuthProviderView{
			Provider:    AuthProviderPhone,
			PhoneMasked: &masked,
			LinkedAt:    phoneVerifiedAt,
		})
	}

	rows, err := r.db.Query(ctx, `
		SELECT provider, email, email_verified, created_at
		FROM user_auth_providers
		WHERE user_id = $1
		ORDER BY created_at ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var p AuthProviderView
		var createdAt time.Time
		if err := rows.Scan(&p.Provider, &p.Email, &p.EmailVerified, &createdAt); err != nil {
			return nil, err
		}
		p.LinkedAt = &createdAt
		providers = append(providers, p)
	}
	return providers, rows.Err()
}

func (r *Repository) LinkGoogleProvider(ctx context.Context, userID string, identity GoogleIdentity) error {
	var existingUserID string
	err := r.db.QueryRow(ctx, `
		SELECT user_id FROM user_auth_providers
		WHERE provider = $1 AND provider_user_id = $2
		LIMIT 1
	`, AuthProviderGoogle, identity.Subject).Scan(&existingUserID)
	if err == nil {
		if existingUserID == userID {
			return nil // idempotent
		}
		return apperrors.New(http.StatusConflict, apperrors.CodeConflict, "this Google account is already linked to another user", nil)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	_, err = r.db.Exec(ctx, `
		INSERT INTO user_auth_providers (user_id, provider, provider_user_id, email, email_verified)
		VALUES ($1, $2, $3, $4, $5)
	`, userID, AuthProviderGoogle, identity.Subject, identity.Email, identity.EmailVerified)
	if err != nil {
		if isUniqueViolation(err) {
			return apperrors.New(http.StatusConflict, apperrors.CodeConflict, "this Google account is already linked", nil)
		}
		return err
	}
	return nil
}

func (r *Repository) UnlinkGoogleProvider(ctx context.Context, userID string) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var phone *string
	var otherProviders int
	if err := tx.QueryRow(ctx, `SELECT phone FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&phone); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM user_auth_providers WHERE user_id = $1 AND provider <> $2`, userID, AuthProviderGoogle).Scan(&otherProviders); err != nil {
		return err
	}

	hasPhone := phone != nil && strings.TrimSpace(*phone) != ""
	if !hasPhone && otherProviders == 0 {
		return apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "cannot unlink the only sign-in method; link a phone number first", nil)
	}

	tag, err := tx.Exec(ctx, `DELETE FROM user_auth_providers WHERE user_id = $1 AND provider = $2`, userID, AuthProviderGoogle)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "google provider is not linked to this account", nil)
	}

	return tx.Commit(ctx)
}

func maskPhone(phone string) string {
	p := strings.TrimSpace(phone)
	if len(p) <= 4 {
		return "****"
	}
	return p[:min(4, len(p))] + "****" + p[len(p)-2:]
}
