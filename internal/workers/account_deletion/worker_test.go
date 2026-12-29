package account_deletion

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestWorker_NilDBIsSafeAndDisabled(t *testing.T) {
	w := NewWorker(nil, nil)
	assert.Equal(t, "account_deletion", w.Name())

	n, err := w.ProcessDue(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 0, n)

	require.NoError(t, w.Run(context.Background()))
}

func TestWorker_ProcessDue_CompletesAndAnonymizes(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	w := NewWorker(db, zap.NewNop())

	mock.ExpectQuery(`SELECT id, user_id[\s\S]*FROM account_deletion_requests`).
		WithArgs(defaultBatchSize).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id"}).
			AddRow("req-1", "user-1"))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE account_deletion_requests[\s\S]*SET status = 'COMPLETED'`).
		WithArgs("req-1", "user-1").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE users[\s\S]*SET status = 'deleted'`).
		WithArgs("user-1").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE auth_sessions[\s\S]*SET revoked_at = NOW\(\)`).
		WithArgs("user-1").
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	n, err := w.ProcessDue(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestWorker_ProcessDue_IdempotentSkipWhenAlreadyCancelledOrCompleted(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	w := NewWorker(db, zap.NewNop())

	mock.ExpectQuery(`SELECT id, user_id[\s\S]*FROM account_deletion_requests`).
		WithArgs(defaultBatchSize).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id"}).
			AddRow("req-1", "user-1"))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE account_deletion_requests`).
		WithArgs("req-1", "user-1").
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()

	n, err := w.ProcessDue(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 0, n)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestWorker_ProcessDue_RollsBackOnUserUpdateErrorAndContinues(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	w := NewWorker(db, zap.NewNop())

	mock.ExpectQuery(`SELECT id, user_id[\s\S]*FROM account_deletion_requests`).
		WithArgs(defaultBatchSize).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id"}).
			AddRow("req-1", "user-1").
			AddRow("req-2", "user-2"))

	// First request fails on user update -> rollback.
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE account_deletion_requests`).
		WithArgs("req-1", "user-1").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE users`).
		WithArgs("user-1").
		WillReturnError(errors.New("db error"))
	mock.ExpectRollback()

	// Second request succeeds.
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE account_deletion_requests`).
		WithArgs("req-2", "user-2").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE users`).
		WithArgs("user-2").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE auth_sessions`).
		WithArgs("user-2").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	n, err := w.ProcessDue(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestWorker_ProcessDue_QueryError(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	w := NewWorker(db, zap.NewNop())

	mock.ExpectQuery(`SELECT id, user_id[\s\S]*FROM account_deletion_requests`).
		WithArgs(defaultBatchSize).
		WillReturnError(errors.New("connection lost"))

	n, err := w.ProcessDue(context.Background())
	require.Error(t, err)
	assert.Equal(t, 0, n)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestWorker_Run_RespectsContextCancel(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	w := NewWorker(db, zap.NewNop())

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err = w.Run(ctx)
	assert.ErrorIs(t, err, context.Canceled)
	assert.NoError(t, mock.ExpectationsWereMet())
}
