package otp

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type OTPRequest struct {
	ID            string
	Phone         string
	Purpose       string
	CodeHMAC      string
	ExpiresAt     time.Time
	Attempts      int
	MaxAttempts   int
	ConsumedAt    *time.Time
	InvalidatedAt *time.Time
	DeviceID      *string
	IP            *string
	SendState     string
	CreatedAt     time.Time
}

// DBTX is implemented by *pgxpool.Pool and pgx.Tx so repository methods can
// run inside a transaction.
type DBTX interface {
	Exec(ctx context.Context, query string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, query string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, query string, args ...any) pgx.Row
}

var _ DBTX = (*pgxpool.Pool)(nil)

type Repository struct {
	db DBTX
}

func NewRepository(db *pgxpool.Pool) *Repository {
	return &Repository{db: db}
}

// ex returns the transactional executor when set, otherwise the pool.
func (r *Repository) ex(ex DBTX) DBTX {
	if ex != nil {
		return ex
	}
	return r.db
}

func scanOTPRequest(row pgx.Row) (*OTPRequest, error) {
	var req OTPRequest
	err := row.Scan(
		&req.ID,
		&req.Phone,
		&req.Purpose,
		&req.CodeHMAC,
		&req.ExpiresAt,
		&req.Attempts,
		&req.MaxAttempts,
		&req.ConsumedAt,
		&req.InvalidatedAt,
		&req.DeviceID,
		&req.IP,
		&req.SendState,
		&req.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &req, nil
}

// Create inserts a new OTP request with send_state='queued'. expires_at is
// computed by the database as NOW() + ttlSeconds seconds so it stays consistent
// with the DB clock used by Verify's guards.
func (r *Repository) Create(ctx context.Context, ex DBTX, id, phone, purpose, codeHMAC string, ttlSeconds int64, maxAttempts int, deviceID, ip *string) (string, error) {
	var insertedID string
	err := r.ex(ex).QueryRow(ctx, `
		INSERT INTO otp_requests (id, phone, purpose, code_hmac, expires_at, max_attempts, device_id, ip, send_state)
		VALUES ($1, $2, $3, $4, NOW() + $5 * interval '1 second', $6, $7, $8, 'queued')
		RETURNING id
	`, id, phone, purpose, codeHMAC, ttlSeconds, maxAttempts, deviceID, ip).Scan(&insertedID)
	if err != nil {
		return "", err
	}
	return insertedID, nil
}

// InvalidateOlder marks every active (unconsumed, uninvalidated, unexpired)
// request for (phone, purpose) as invalidated, except excludeID when non-empty.
// Used by Issue so only one active request exists per phone+purpose.
func (r *Repository) InvalidateOlder(ctx context.Context, ex DBTX, phone, purpose, excludeID string) (int64, error) {
	query := `
		UPDATE otp_requests
		SET invalidated_at = NOW()
		WHERE phone = $1
		  AND purpose = $2
		  AND consumed_at IS NULL
		  AND invalidated_at IS NULL
	`
	args := []any{phone, purpose}
	// excludeID is compared against the uuid id column, so it must not be
	// typed as text (postgres has no uuid <> text operator). When empty,
	// invalidate every active request for (phone, purpose).
	if excludeID != "" {
		query += " AND id <> $" + strconv.Itoa(len(args)+1)
		args = append(args, excludeID)
	}
	tag, err := r.ex(ex).Exec(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// FindByID returns the request by id, or pgx.ErrNoRows when absent.
func (r *Repository) FindByID(ctx context.Context, ex DBTX, id string) (*OTPRequest, error) {
	row := r.ex(ex).QueryRow(ctx, `
		SELECT id, phone, purpose, code_hmac, expires_at, attempts, max_attempts,
		       consumed_at, invalidated_at, device_id, ip, send_state, created_at
		FROM otp_requests
		WHERE id = $1
		LIMIT 1
	`, id)
	return scanOTPRequest(row)
}

// IncrementAttemptsGuarded atomically increments attempts by one only when the
// request is unconsumed, uninvalidated, unexpired and below max_attempts.
// Returns the updated row or pgx.ErrNoRows when no attempt was allowed.
func (r *Repository) IncrementAttemptsGuarded(ctx context.Context, ex DBTX, id string) (*OTPRequest, error) {
	row := r.ex(ex).QueryRow(ctx, `
		UPDATE otp_requests
		SET attempts = attempts + 1
		WHERE id = $1
		  AND consumed_at IS NULL
		  AND invalidated_at IS NULL
		  AND expires_at > NOW()
		  AND attempts < max_attempts
		RETURNING id, phone, purpose, code_hmac, expires_at, attempts, max_attempts,
		          consumed_at, invalidated_at, device_id, ip, send_state, created_at
	`, id)
	return scanOTPRequest(row)
}

// Consume atomically marks the request consumed and returns its phone.
// Exactly one concurrent caller wins (UPDATE ... WHERE consumed_at IS NULL).
func (r *Repository) Consume(ctx context.Context, ex DBTX, id string) (string, error) {
	var phone string
	err := r.ex(ex).QueryRow(ctx, `
		UPDATE otp_requests
		SET consumed_at = NOW()
		WHERE id = $1
		  AND consumed_at IS NULL
		  AND invalidated_at IS NULL
		  AND expires_at > NOW()
		RETURNING phone
	`, id).Scan(&phone)
	return phone, err
}

// Invalidate marks the request invalidated.
func (r *Repository) Invalidate(ctx context.Context, ex DBTX, id string) (int64, error) {
	tag, err := r.ex(ex).Exec(ctx, `
		UPDATE otp_requests
		SET invalidated_at = NOW()
		WHERE id = $1
	`, id)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// FindActive returns the most recent active request for (phone, purpose).
func (r *Repository) FindActive(ctx context.Context, ex DBTX, phone, purpose string) (*OTPRequest, error) {
	row := r.ex(ex).QueryRow(ctx, `
		SELECT id, phone, purpose, code_hmac, expires_at, attempts, max_attempts,
		       consumed_at, invalidated_at, device_id, ip, send_state, created_at
		FROM otp_requests
		WHERE phone = $1
		  AND purpose = $2
		  AND consumed_at IS NULL
		  AND invalidated_at IS NULL
		  AND expires_at > NOW()
		ORDER BY created_at DESC
		LIMIT 1
	`, phone, purpose)
	return scanOTPRequest(row)
}

// CleanupExpired deletes expired requests and returns the number removed.
func (r *Repository) CleanupExpired(ctx context.Context, ex DBTX) (int64, error) {
	tag, err := r.ex(ex).Exec(ctx, `
		DELETE FROM otp_requests
		WHERE expires_at < NOW()
	`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// FindByPhone returns all OTP requests for a given phone number, ordered by
// creation time descending (most recent first).
func (r *Repository) FindByPhone(ctx context.Context, ex DBTX, phone string) ([]*OTPRequest, error) {
	rows, err := r.ex(ex).Query(ctx, `
		SELECT id, phone, purpose, code_hmac, expires_at, attempts, max_attempts,
		       consumed_at, invalidated_at, device_id, ip, send_state, created_at
		FROM otp_requests
		WHERE phone = $1
		ORDER BY created_at DESC
	`, phone)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var reqs []*OTPRequest
	for rows.Next() {
		req, err := scanOTPRequest(rows)
		if err != nil {
			return nil, err
		}
		reqs = append(reqs, req)
	}
	return reqs, rows.Err()
}
