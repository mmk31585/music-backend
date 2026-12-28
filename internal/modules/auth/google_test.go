package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/mmk31585/music-backend/internal/common/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeGoogleRepo struct {
	bySub       map[string]User
	createErr   error
	linkErr     error
	unlinkErr   error
	providers   []AuthProviderView
	createdUser User
}

func newFakeGoogleRepo() *fakeGoogleRepo {
	return &fakeGoogleRepo{bySub: make(map[string]User)}
}

func (f *fakeGoogleRepo) FindUserByAuthProvider(_ context.Context, provider, providerUserID string) (User, error) {
	if provider != AuthProviderGoogle {
		return User{}, pgx.ErrNoRows
	}
	u, ok := f.bySub[providerUserID]
	if !ok {
		return User{}, pgx.ErrNoRows
	}
	return u, nil
}

func (f *fakeGoogleRepo) CreateUserWithGoogle(_ context.Context, identity GoogleIdentity, username string) (User, error) {
	if f.createErr != nil {
		return User{}, f.createErr
	}
	pic := identity.Picture
	u := User{
		ID:          "11111111-1111-1111-1111-111111111111",
		Email:       identity.Email,
		Username:    username,
		DisplayName: identity.Name,
		AvatarURL:   &pic,
		Role:        UserRoleListener,
		IsActive:    true,
		Status:      UserStatusActive,
	}
	f.bySub[identity.Subject] = u
	f.createdUser = u
	return u, nil
}

func (f *fakeGoogleRepo) ListAuthProviders(_ context.Context, _ string) ([]AuthProviderView, error) {
	return f.providers, nil
}

func (f *fakeGoogleRepo) LinkGoogleProvider(_ context.Context, _ string, _ GoogleIdentity) error {
	return f.linkErr
}

func (f *fakeGoogleRepo) UnlinkGoogleProvider(_ context.Context, _ string) error {
	return f.unlinkErr
}

type fakeSessionAuthRepo struct {
	RepositoryInterface
	createdSessionID string
}

func (f *fakeSessionAuthRepo) CreateSession(_ context.Context, _ string, _ string, _ *string, _ *string, _ time.Time) (string, error) {
	if f.createdSessionID == "" {
		f.createdSessionID = "22222222-2222-2222-2222-222222222222"
	}
	return f.createdSessionID, nil
}

func makeTestJWKSServer(t *testing.T, kid string, priv *rsa.PrivateKey) *httptest.Server {
	t.Helper()
	pub := &priv.PublicKey
	jwks := googleJWKS{
		Keys: []googleJWK{{
			Kty: "RSA",
			Kid: kid,
			Use: "sig",
			Alg: "RS256",
			N:   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			E:   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
		}},
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jwks)
	}))
}

func signTestIDToken(t *testing.T, priv *rsa.PrivateKey, kid string, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = kid
	signed, err := tok.SignedString(priv)
	require.NoError(t, err)
	return signed
}

func TestGoogleJWKSVerifier(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	srv := makeTestJWKSServer(t, "test-kid-1", priv)
	defer srv.Close()

	clientID := "test-client.apps.googleusercontent.com"
	verifier := NewGoogleJWKSVerifier(clientID)
	verifier.certsURL = srv.URL

	t.Run("valid token", func(t *testing.T) {
		raw := signTestIDToken(t, priv, "test-kid-1", jwt.MapClaims{
			"iss":            "https://accounts.google.com",
			"aud":            clientID,
			"sub":            "1234567890",
			"email":          "User@Example.COM",
			"email_verified": true,
			"name":           "Ali Reza",
			"picture":        "https://lh3.googleusercontent.com/photo.jpg",
			"exp":            time.Now().Add(time.Hour).Unix(),
		})
		id, verr := verifier.Verify(context.Background(), raw)
		require.NoError(t, verr)
		assert.Equal(t, "1234567890", id.Subject)
		assert.Equal(t, "user@example.com", id.Email)
		assert.True(t, id.EmailVerified)
		assert.Equal(t, "Ali Reza", id.Name)
		assert.Equal(t, "https://lh3.googleusercontent.com/photo.jpg", id.Picture)
	})

	t.Run("wrong audience rejected", func(t *testing.T) {
		raw := signTestIDToken(t, priv, "test-kid-1", jwt.MapClaims{
			"iss":            "https://accounts.google.com",
			"aud":            "other-client.apps.googleusercontent.com",
			"sub":            "123",
			"email":          "a@b.com",
			"email_verified": true,
			"exp":            time.Now().Add(time.Hour).Unix(),
		})
		_, verr := verifier.Verify(context.Background(), raw)
		require.Error(t, verr)
	})

	t.Run("wrong issuer rejected", func(t *testing.T) {
		raw := signTestIDToken(t, priv, "test-kid-1", jwt.MapClaims{
			"iss":            "https://evil.example.com",
			"aud":            clientID,
			"sub":            "123",
			"email":          "a@b.com",
			"email_verified": true,
			"exp":            time.Now().Add(time.Hour).Unix(),
		})
		_, verr := verifier.Verify(context.Background(), raw)
		require.Error(t, verr)
	})

	t.Run("unverified email rejected", func(t *testing.T) {
		raw := signTestIDToken(t, priv, "test-kid-1", jwt.MapClaims{
			"iss":            "https://accounts.google.com",
			"aud":            clientID,
			"sub":            "123",
			"email":          "a@b.com",
			"email_verified": false,
			"exp":            time.Now().Add(time.Hour).Unix(),
		})
		_, verr := verifier.Verify(context.Background(), raw)
		require.Error(t, verr)
	})

	t.Run("expired token rejected", func(t *testing.T) {
		raw := signTestIDToken(t, priv, "test-kid-1", jwt.MapClaims{
			"iss":            "https://accounts.google.com",
			"aud":            clientID,
			"sub":            "123",
			"email":          "a@b.com",
			"email_verified": true,
			"exp":            time.Now().Add(-time.Hour).Unix(),
		})
		_, verr := verifier.Verify(context.Background(), raw)
		require.Error(t, verr)
	})
}

func TestGoogleAuthService_LoginFlow(t *testing.T) {
	tokens := NewTokenManager("access-secret-12345678901234567890", "refresh-secret-12345678901234567890", 15*time.Minute, 30*24*time.Hour)
	authRepo := &fakeSessionAuthRepo{}
	authSvc := NewService(authRepo, tokens)
	googleRepo := newFakeGoogleRepo()

	identity := &GoogleIdentity{
		Subject:       "google-sub-42",
		Email:         "sara.music@example.com",
		EmailVerified: true,
		Name:          "Sara",
		Picture:       "https://lh3.googleusercontent.com/sara.png",
	}

	svc := NewGoogleAuthServiceWithVerifier(authSvc, authRepo, googleRepo, func(_ context.Context, raw string) (*GoogleIdentity, error) {
		if raw != "good-token" {
			return nil, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid google token", nil)
		}
		return identity, nil
	}, nil)

	// 1. First login creates user and marks isNewUser=true
	resp1, err := svc.LoginWithGoogle(context.Background(), "good-token", "test-ua", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, resp1.IsNewUser)
	assert.Equal(t, "Sara", resp1.User.DisplayName)
	assert.Equal(t, "sara.music", resp1.User.Username)
	assert.NotEmpty(t, resp1.AccessToken)
	assert.NotEmpty(t, resp1.RefreshToken)

	// 2. Second login reuses user and marks isNewUser=false
	resp2, err := svc.LoginWithGoogle(context.Background(), "good-token", "test-ua", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, resp2.IsNewUser)
	assert.Equal(t, resp1.User.ID, resp2.User.ID)

	// 3. Invalid token returns unauthorized
	_, err = svc.LoginWithGoogle(context.Background(), "bad-token", "test-ua", "127.0.0.1")
	require.Error(t, err)

	// 4. Suspended account returns forbidden
	suspended := googleRepo.bySub[identity.Subject]
	suspended.Status = UserStatusSuspended
	googleRepo.bySub[identity.Subject] = suspended
	_, err = svc.LoginWithGoogle(context.Background(), "good-token", "test-ua", "127.0.0.1")
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.True(t, errors.As(err, &appErr))
	assert.Equal(t, http.StatusForbidden, appErr.StatusCode)
}

func TestGoogleLoginHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tokens := NewTokenManager("access-secret-12345678901234567890", "refresh-secret-12345678901234567890", 15*time.Minute, 30*24*time.Hour)
	authRepo := &fakeSessionAuthRepo{}
	authSvc := NewService(authRepo, tokens)
	googleRepo := newFakeGoogleRepo()

	svc := NewGoogleAuthServiceWithVerifier(authSvc, authRepo, googleRepo, func(_ context.Context, raw string) (*GoogleIdentity, error) {
		if raw == "invalid" {
			return nil, apperrors.New(http.StatusUnauthorized, apperrors.CodeUnauthorized, "invalid google token", nil)
		}
		return &GoogleIdentity{
			Subject:       "sub-http",
			Email:         "test@muse.ir",
			EmailVerified: true,
			Name:          "Test User",
		}, nil
	}, nil)

	h := NewHandler(authSvc, validator.New()).WithGoogleAuth(svc)
	r := gin.New()
	r.POST("/auth/google", h.GoogleLoginHandler)

	// Valid new user -> 201
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/auth/google", bytes.NewBufferString(`{"id_token":"valid"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusCreated, w.Code)

	// Invalid token -> 401
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/auth/google", bytes.NewBufferString(`{"id_token":"invalid"}`))
	req2.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w2, req2)
	assert.Equal(t, http.StatusUnauthorized, w2.Code)

	// Missing id_token -> 422
	w3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodPost, "/auth/google", bytes.NewBufferString(`{}`))
	req3.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w3, req3)
	assert.Equal(t, http.StatusUnprocessableEntity, w3.Code)
}

func TestMaskPhoneAndDeriveUsername(t *testing.T) {
	assert.Equal(t, "+989****89", maskPhone("+989123456789"))
	assert.Equal(t, "****", maskPhone("123"))
	assert.Equal(t, "ali.reza", deriveUsernameFromGoogle(GoogleIdentity{Email: "Ali.Reza@gmail.com"}))
	assert.Contains(t, deriveUsernameFromGoogle(GoogleIdentity{Email: "a@b.com"}), "user_")
}
