package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/mmk31585/music-backend/migrations"
)

// migrationAdvisoryLockID is a fixed session-scoped Postgres advisory lock key
// ("MUSE_MIG") that prevents concurrent startups/cold starts from racing DDL.
const migrationAdvisoryLockID int64 = 0x4d5553455f4d4947

// resolveURL resolves ${VAR} references in a connection string.
// If the entire value is ${VAR_NAME}, it is replaced with os.Getenv(VAR_NAME).
func resolveURL(value string) string {
	if strings.HasPrefix(value, "${") && strings.HasSuffix(value, "}") {
		name := value[2 : len(value)-1]
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	return value
}

func RunMigrations(databaseURL string) error {
	databaseURL = resolveURL(databaseURL)
	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return fmt.Errorf("open migration db: %w", err)
	}
	defer func() { _ = db.Close() }()

	// Hold a Postgres advisory lock on a dedicated session so concurrent
	// instances (e.g. serverless cold starts, multiple replicas) serialize
	// migrations safely.
	ctx := context.Background()
	lockConn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration lock conn: %w", err)
	}
	defer func() { _ = lockConn.Close() }()

	if _, err := lockConn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", migrationAdvisoryLockID); err != nil {
		return fmt.Errorf("acquire migration advisory lock: %w", err)
	}
	defer func() {
		_, _ = lockConn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", migrationAdvisoryLockID)
	}()

	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("set goose dialect: %w", err)
	}

	// Use embedded migrations so the binary does not depend on the
	// migrations/ directory existing in the deployment artifact.
	goose.SetBaseFS(migrations.FS)
	if err := goose.Up(db, "."); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}

	return nil
}
