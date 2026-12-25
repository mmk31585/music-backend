package upload

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubUploadRepo struct {
	RepositoryInterface
	incErr         error
	createErr      error
	incCalls       int
	decCalls       int
	lastCreatedIDs []string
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
