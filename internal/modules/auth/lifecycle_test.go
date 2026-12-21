package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/mmk31585/music-backend/internal/common/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeLifecycleRepo struct {
	users           map[string]User
	phoneChanges    map[string]PhoneChangeRequest
	deletions       []AccountDeletionRequest
	cancelledPhones int64
}

func newFakeLifecycleRepo() *fakeLifecycleRepo {
	return &fakeLifecycleRepo{
		users:        make(map[string]User),
		phoneChanges: make(map[string]PhoneChangeRequest),
	}
}

func (r *fakeLifecycleRepo) FindUserByID(_ context.Context, id string) (User, error) {
	u, ok := r.users[id]
	if !ok {
		return User{}, pgx.ErrNoRows
	}
	return u, nil
}

func (r *fakeLifecycleRepo) FindUserByPhone(_ context.Context, phone string) (User, error) {
	for _, u := range r.users {
		if u.Phone != nil && *u.Phone == phone {
			return u, nil
		}
	}
	return User{}, pgx.ErrNoRows
}

func (r *fakeLifecycleRepo) CancelPendingPhoneChangeRequests(_ context.Context, userID string) (int64, error) {
	var n int64
	for id, req := range r.phoneChanges {
		if req.UserID == userID && (req.Status == PhoneChangeStatusPendingCurrent || req.Status == PhoneChangeStatusPendingNew) {
			req.Status = PhoneChangeStatusCancelled
			r.phoneChanges[id] = req
			n++
		}
	}
	r.cancelledPhones += n
	return n, nil
}

func (r *fakeLifecycleRepo) CreatePhoneChangeRequest(_ context.Context, req PhoneChangeRequest) (PhoneChangeRequest, error) {
	req.CreatedAt = time.Now().UTC()
	r.phoneChanges[req.ID] = req
	return req, nil
}

func (r *fakeLifecycleRepo) GetPhoneChangeRequestByIDForUser(_ context.Context, requestID, userID string) (PhoneChangeRequest, error) {
	req, ok := r.phoneChanges[requestID]
	if !ok || req.UserID != userID {
		return PhoneChangeRequest{}, pgx.ErrNoRows
	}
	return req, nil
}

func (r *fakeLifecycleRepo) MarkPhoneChangeExpired(_ context.Context, requestID, userID string) error {
	if req, ok := r.phoneChanges[requestID]; ok && req.UserID == userID {
		req.Status = PhoneChangeStatusExpired
		r.phoneChanges[requestID] = req
	}
	return nil
}

func (r *fakeLifecycleRepo) TransitionPhoneChangeToNewVerification(_ context.Context, requestID, userID, newOTPRequestID string) (PhoneChangeRequest, error) {
	req, ok := r.phoneChanges[requestID]
	if !ok || req.UserID != userID {
		return PhoneChangeRequest{}, pgx.ErrNoRows
	}
	req.Status = PhoneChangeStatusPendingNew
	req.NewOTPRequestID = &newOTPRequestID
	r.phoneChanges[requestID] = req
	return req, nil
}

func (r *fakeLifecycleRepo) CompletePhoneChangeAtomic(ctx context.Context, requestID, userID, newPhone string, onComplete func(ctx context.Context, tx pgx.Tx) error) (PhoneChangeRequest, error) {
	for _, u := range r.users {
		if u.ID != userID && u.Phone != nil && *u.Phone == newPhone {
			return PhoneChangeRequest{}, ErrPhoneAlreadyRegistered()
		}
	}
	req := r.phoneChanges[requestID]
	now := time.Now().UTC()
	req.Status = PhoneChangeStatusCompleted
	req.CompletedAt = &now
	r.phoneChanges[requestID] = req

	u := r.users[userID]
	np := newPhone
	u.Phone = &np
	u.PhoneVerifiedAt = &now
	r.users[userID] = u

	if onComplete != nil {
		if err := onComplete(ctx, nil); err != nil {
			return PhoneChangeRequest{}, err
		}
	}
	return req, nil
}

func (r *fakeLifecycleRepo) GetPendingAccountDeletionRequest(_ context.Context, userID string) (*AccountDeletionRequest, error) {
	for i := len(r.deletions) - 1; i >= 0; i-- {
		if r.deletions[i].UserID == userID && r.deletions[i].Status == AccountDeletionStatusPending {
			cp := r.deletions[i]
			return &cp, nil
		}
	}
	return nil, pgx.ErrNoRows
}

func (r *fakeLifecycleRepo) GetLatestAccountDeletionRequest(_ context.Context, userID string) (*AccountDeletionRequest, error) {
	for i := len(r.deletions) - 1; i >= 0; i-- {
		if r.deletions[i].UserID == userID {
			cp := r.deletions[i]
			return &cp, nil
		}
	}
	return nil, pgx.ErrNoRows
}

func (r *fakeLifecycleRepo) CreateAccountDeletionRequest(_ context.Context, req AccountDeletionRequest) (AccountDeletionRequest, error) {
	r.deletions = append(r.deletions, req)
	return req, nil
}

func (r *fakeLifecycleRepo) CancelPendingAccountDeletionRequest(_ context.Context, userID string) (*AccountDeletionRequest, error) {
	for i := len(r.deletions) - 1; i >= 0; i-- {
		if r.deletions[i].UserID == userID && r.deletions[i].Status == AccountDeletionStatusPending {
			now := time.Now().UTC()
			r.deletions[i].Status = AccountDeletionStatusCancelled
			r.deletions[i].CancelledAt = &now
			cp := r.deletions[i]
			return &cp, nil
		}
	}
	return nil, pgx.ErrNoRows
}

type fakeOTPVerifier struct {
	nextID    string
	verifyErr error
	requests  []string
}

func (f *fakeOTPVerifier) RequestOTP(_ context.Context, phone, _, _, purpose string) (*OtpRequestResult, error) {
	f.requests = append(f.requests, phone+":"+purpose)
	return &OtpRequestResult{RequestID: f.nextID, ExpiresIn: 120, ResendAfter: 60}, nil
}

func (f *fakeOTPVerifier) VerifyOTPCode(_ context.Context, _, _, _ string) error {
	return f.verifyErr
}

type fakeSessionRevoker struct {
	called         bool
	includeCurrent bool
	revokedCount   int64
}

func (f *fakeSessionRevoker) DeleteAllSessions(_ context.Context, _, _ string, includeCurrent bool) (int64, error) {
	f.called = true
	f.includeCurrent = includeCurrent
	return f.revokedCount, nil
}

type recordingAudit struct {
	events []string
}

func (a *recordingAudit) Record(_ context.Context, eventType string, _ *string, _ map[string]any) error {
	a.events = append(a.events, eventType)
	return nil
}

func (a *recordingAudit) RecordWithTx(_ context.Context, _ pgx.Tx, eventType string, _ *string, _ *string, _ map[string]any) error {
	a.events = append(a.events, eventType)
	return nil
}

func TestLifecycle_PhoneChangeFullFlow(t *testing.T) {
	repo := newFakeLifecycleRepo()
	oldPhone := "+989121111111"
	repo.users["u-1"] = User{ID: "u-1", Phone: &oldPhone, Status: UserStatusActive, IsActive: true}

	otp := &fakeOTPVerifier{nextID: "otp-cur"}
	audit := &recordingAudit{}
	svc := NewLifecycleService(repo, &fakeSessionRevoker{}, otp, audit)

	// Step 1: Request change
	res1, err := svc.RequestPhoneChange(context.Background(), "u-1", "09122222222", "127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, PhoneChangeStatusPendingCurrent, res1.Status)
	assert.Equal(t, []string{"+989121111111:phone_change_current"}, otp.requests)

	// Step 2: Verify current phone
	otp.nextID = "otp-new"
	res2, err := svc.VerifyCurrentPhoneChange(context.Background(), "u-1", res1.RequestID, "123456", "127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, PhoneChangeStatusPendingNew, res2.Status)
	assert.Equal(t, "+989122222222:phone_change_new", otp.requests[1])

	// Step 3: Verify new phone
	res3, err := svc.VerifyNewPhoneChange(context.Background(), "u-1", res1.RequestID, "654321", "127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, PhoneChangeStatusCompleted, res3.Status)
	require.NotNil(t, res3.CompletedAt)
	require.NotNil(t, repo.users["u-1"].Phone)
	assert.Equal(t, "+989122222222", *repo.users["u-1"].Phone)
	assert.Equal(t, []string{EventPhoneChangeRequested, EventPhoneChangeCompleted}, audit.events)
}

func TestLifecycle_PhoneChangeRejectsDuplicate(t *testing.T) {
	repo := newFakeLifecycleRepo()
	p1 := "+989121111111"
	p2 := "+989122222222"
	repo.users["u-1"] = User{ID: "u-1", Phone: &p1}
	repo.users["u-2"] = User{ID: "u-2", Phone: &p2}

	svc := NewLifecycleService(repo, &fakeSessionRevoker{}, &fakeOTPVerifier{nextID: "otp-1"}, &recordingAudit{})
	_, err := svc.RequestPhoneChange(context.Background(), "u-1", "09122222222", "127.0.0.1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already registered")
}

func TestLifecycle_AccountDeletionFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeLifecycleRepo()
	revoker := &fakeSessionRevoker{revokedCount: 3}
	audit := &recordingAudit{}
	svc := NewLifecycleService(repo, revoker, &fakeOTPVerifier{}, audit)

	h := NewHandler(nil, validator.New()).WithLifecycle(svc)
	r := gin.New()
	authMW := func(c *gin.Context) {
		c.Set(UserIDContextKey, "u-1")
		c.Next()
	}
	RegisterRoutes(r.Group("/api/v1"), h, authMW, authMW, nil)

	// Initially none
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/deletion-request", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"data":null`)

	// Create deletion request
	body, _ := json.Marshal(map[string]string{"reason": "taking a break"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/me/deletion-request", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code)
	assert.True(t, revoker.called)
	assert.True(t, revoker.includeCurrent)
	assert.Contains(t, w.Body.String(), AccountDeletionStatusPending)
	assert.Equal(t, []string{EventAccountDeletionRequested}, audit.events)

	// Duplicate returns 409
	req = httptest.NewRequest(http.MethodPost, "/api/v1/me/deletion-request", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusConflict, w.Code)

	// Cancel deletion request
	req = httptest.NewRequest(http.MethodPost, "/api/v1/me/deletion-request/cancel", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), AccountDeletionStatusCancelled)
	assert.Equal(t, []string{EventAccountDeletionRequested, EventAccountDeletionCancelled}, audit.events)
}
