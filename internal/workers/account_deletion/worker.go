package account_deletion

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"go.uber.org/zap"
)

const (
	defaultInterval  = time.Hour
	defaultBatchSize = 50
)

// Worker periodically processes due account deletion requests by marking the
// request completed, soft-deleting and anonymizing the user record, and
// revoking all active sessions inside a single transaction per request.
type Worker struct {
	db        *sql.DB
	logger    *zap.Logger
	interval  time.Duration
	batchSize int
}

// NewWorker creates an AccountDeletionWorker. If db is nil the worker stays
// disabled and safely returns nil without touching the database.
func NewWorker(db *sql.DB, logger *zap.Logger) *Worker {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &Worker{
		db:        db,
		logger:    logger,
		interval:  defaultInterval,
		batchSize: defaultBatchSize,
	}
}

func (w *Worker) Name() string {
	return "account_deletion"
}

func (w *Worker) Run(ctx context.Context) error {
	defer func() {
		if r := recover(); r != nil {
			w.logger.Error("account_deletion worker panicked", zap.Any("recover", r))
		}
	}()

	if w.db == nil {
		w.logger.Info("account_deletion worker disabled: db is nil")
		return nil
	}

	if ctx.Err() != nil {
		return ctx.Err()
	}

	if _, err := w.ProcessDue(ctx); err != nil {
		w.logger.Error("initial account deletion pass failed", zap.Error(err))
	}

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if _, err := w.ProcessDue(ctx); err != nil {
				w.logger.Error("account deletion pass failed", zap.Error(err))
			}
		}
	}
}

type dueRequest struct {
	id     string
	userID string
}

// ProcessDue finds pending account deletion requests whose grace period has
// elapsed and processes each one atomically. Returns the number of requests
// actually completed in this pass.
func (w *Worker) ProcessDue(ctx context.Context) (int, error) {
	if w.db == nil {
		return 0, nil
	}

	rows, err := w.db.QueryContext(ctx, `
		SELECT id, user_id
		FROM account_deletion_requests
		WHERE status = 'PENDING_DELETION'
		  AND scheduled_at <= NOW()
		ORDER BY scheduled_at ASC
		LIMIT $1
	`, w.batchSize)
	if err != nil {
		return 0, fmt.Errorf("query due deletion requests: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var due []dueRequest
	for rows.Next() {
		var req dueRequest
		if err := rows.Scan(&req.id, &req.userID); err != nil {
			return 0, fmt.Errorf("scan due deletion request: %w", err)
		}
		due = append(due, req)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate due deletion requests: %w", err)
	}

	completed := 0
	for _, req := range due {
		done, err := w.processOne(ctx, req.id, req.userID)
		if err != nil {
			w.logger.Error("failed to process account deletion request",
				zap.String("request_id", req.id),
				zap.String("user_id", req.userID),
				zap.Error(err),
			)
			continue
		}
		if done {
			completed++
		}
	}

	if completed > 0 {
		w.logger.Info("processed due account deletion requests", zap.Int("count", completed))
	}
	return completed, nil
}

// processOne executes completion, user anonymization/soft-deletion, and session
// revocation inside a single transaction. Returns (false, nil) if the request
// was already completed, cancelled, or no longer eligible.
func (w *Worker) processOne(ctx context.Context, requestID, userID string) (bool, error) {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		UPDATE account_deletion_requests
		SET status = 'COMPLETED',
		    completed_at = NOW()
		WHERE id = $1
		  AND user_id = $2
		  AND status = 'PENDING_DELETION'
		  AND scheduled_at <= NOW()
	`, requestID, userID)
	if err != nil {
		return false, fmt.Errorf("complete deletion request: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("deletion request rows affected: %w", err)
	}
	if affected == 0 {
		return false, nil
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE users
		SET status = 'deleted',
		    is_active = FALSE,
		    email = NULL,
		    phone = NULL,
		    phone_verified_at = NULL,
		    password_hash = NULL,
		    username = 'deleted_' || replace(id::text, '-', ''),
		    display_name = 'Deleted User',
		    avatar_url = NULL,
		    bio = '',
		    location = '',
		    website = '',
		    social_links = '{}'::jsonb,
		    header_image_url = '',
		    updated_at = NOW()
		WHERE id = $1
		  AND status <> 'deleted'
	`, userID); err != nil {
		return false, fmt.Errorf("anonymize user: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE auth_sessions
		SET revoked_at = NOW(),
		    revoked_reason = 'account_deleted'
		WHERE user_id = $1
		  AND revoked_at IS NULL
	`, userID); err != nil {
		return false, fmt.Errorf("revoke sessions: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit tx: %w", err)
	}
	return true, nil
}
