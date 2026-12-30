package analytics_retention

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// Worker periodically deletes analytics_events older than the configured
// retention window so the self-hosted analytics table does not grow without
// bound.
type Worker struct {
	db            *pgxpool.Pool
	logger        *zap.Logger
	retentionDays int
}

func NewWorker(db *pgxpool.Pool, logger *zap.Logger, retentionDays int) *Worker {
	return &Worker{
		db:            db,
		logger:        logger,
		retentionDays: retentionDays,
	}
}

func (w *Worker) Name() string {
	return "analytics_retention"
}

func (w *Worker) Run(ctx context.Context) error {
	defer func() {
		if r := recover(); r != nil {
			w.logger.Error("analytics_retention worker panicked", zap.Any("recover", r))
		}
	}()

	// Run once immediately, then on a daily ticker.
	if err := w.pruneOldEvents(ctx); err != nil {
		w.logger.Error("initial analytics retention prune failed", zap.Error(err))
	}

	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := w.pruneOldEvents(ctx); err != nil {
				w.logger.Error("analytics retention prune failed", zap.Error(err))
			}
		}
	}
}

// pruneOldEvents deletes analytics_events rows older than the retention window.
func (w *Worker) pruneOldEvents(ctx context.Context) error {
	tag, err := w.db.Exec(ctx, `
		DELETE FROM analytics_events
		WHERE created_at < NOW() - ($1 * interval '1 day')
	`, w.retentionDays)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		w.logger.Info("pruned old analytics events",
			zap.Int64("count", tag.RowsAffected()),
			zap.Int("retention_days", w.retentionDays),
		)
	}
	return nil
}
