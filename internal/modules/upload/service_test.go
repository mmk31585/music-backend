package upload

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubUploadRepo struct {
	RepositoryInterface
	incErr         error
	createErr      error
	deleteErr      error
	drafts         map[string]Draft
	incCalls       int
	decCalls       int
	deletedIDs     []string
	lastCreatedIDs []string
}

func (s *stubUploadRepo) GetDraft(_ context.Context, id string) (Draft, error) {
	if s.drafts != nil {
		if d, ok := s.drafts[id]; ok {
			return d, nil
		}
	}
	return Draft{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "draft not found", nil)
}

func (s *stubUploadRepo) GetCoverAssets(_ context.Context, _ string) ([]DraftCoverAsset, error) {
	return nil, nil
}

func (s *stubUploadRepo) DeleteDraft(_ context.Context, id string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	s.deletedIDs = append(s.deletedIDs, id)
	return nil
}

func (s *stubUploadRepo) IncrementSlots(_ context.Context, _ string) error {
	s.incCalls++
	return s.incErr
}

func (s *stubUploadRepo) DecrementSlots(_ context.Context, _ string) error {
	s.decCalls++
	return nil
}

func (s *stubUploadRepo) CreateDraft(_ context.Context, d Draft) (Draft, error) {
	s.lastCreatedIDs = append(s.lastCreatedIDs, d.ID)
	if s.createErr != nil {
		return Draft{}, s.createErr
	}
	return d, nil
}

func TestServiceCreateDraft_UniqueUUIDAndAtomicSlotReservation(t *testing.T) {
	repo := &stubUploadRepo{}
	svc := NewService(repo, nil)

	d1, err := svc.CreateDraft(context.Background(), "user-1", CreateUploadRequest{Filename: "a.mp3"})
	require.NoError(t, err)
	d2, err := svc.CreateDraft(context.Background(), "user-1", CreateUploadRequest{Filename: "b.mp3"})
	require.NoError(t, err)

	assert.True(t, strings.HasPrefix(d1.ID, "draft_"))
	assert.True(t, strings.HasPrefix(d2.ID, "draft_"))
	assert.NotEqual(t, d1.ID, d2.ID)
	assert.Equal(t, 2, repo.incCalls)
	assert.Equal(t, 0, repo.decCalls)
}

func TestServiceCreateDraft_ReleasesSlotOnCreateFailure(t *testing.T) {
	repo := &stubUploadRepo{createErr: errors.New("db insert failed")}
	svc := NewService(repo, nil)

	_, err := svc.CreateDraft(context.Background(), "user-1", CreateUploadRequest{Filename: "a.mp3"})
	require.Error(t, err)
	assert.Equal(t, 1, repo.incCalls)
	assert.Equal(t, 1, repo.decCalls)
}

func TestServiceCreateDraft_RejectsWhenSlotLimitReached(t *testing.T) {
	limitErr := apperrors.New(http.StatusTooManyRequests, apperrors.CodeTooManyRequests, "upload slot limit reached", nil)
	repo := &stubUploadRepo{incErr: limitErr}
	svc := NewService(repo, nil)

	_, err := svc.CreateDraft(context.Background(), "user-1", CreateUploadRequest{Filename: "a.mp3"})
	require.Error(t, err)
	assert.Equal(t, 1, repo.incCalls)
	assert.Equal(t, 0, repo.decCalls)
	assert.Empty(t, repo.lastCreatedIDs)
}

func TestServiceDeleteDraft_FlexiblePrefixAndSlotRelease(t *testing.T) {
	rawID := uuid.NewString()
	storedID := "draft_" + rawID
	repo := &stubUploadRepo{
		drafts: map[string]Draft{
			storedID: {ID: storedID, UploadedBy: "user-1", Status: "pending"},
		},
	}
	svc := NewService(repo, nil)

	deleted, err := svc.DeleteDraft(context.Background(), rawID, "user-1")
	require.NoError(t, err)
	assert.Equal(t, storedID, deleted.ID)
	assert.Equal(t, []string{storedID}, repo.deletedIDs)
	assert.Equal(t, 1, repo.decCalls)
}

func TestServiceDeleteDraft_RejectsNonOwnerAndPublished(t *testing.T) {
	repo := &stubUploadRepo{
		drafts: map[string]Draft{
			"draft_1": {ID: "draft_1", UploadedBy: "owner", Status: "pending"},
			"draft_2": {ID: "draft_2", UploadedBy: "owner", Status: "published"},
		},
	}
	svc := NewService(repo, nil)

	_, err := svc.DeleteDraft(context.Background(), "draft_1", "other")
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusForbidden, appErr.StatusCode)

	_, err = svc.DeleteDraft(context.Background(), "draft_2", "owner")
	require.Error(t, err)
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, http.StatusConflict, appErr.StatusCode)
	assert.Empty(t, repo.deletedIDs)
}
