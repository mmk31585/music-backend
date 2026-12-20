package realtime

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	DeviceStatusOnline  = "online"
	DeviceStatusOffline = "offline"
)

// RepositoryInterface defines the data access contract for devices.
type RepositoryInterface interface {
	RegisterDevice(ctx context.Context, device Device) (Device, error)
	FindDeviceByID(ctx context.Context, id string) (Device, error)
	FindDeviceByDeviceID(ctx context.Context, userID, deviceID string) (Device, error)
	ListDevicesForUser(ctx context.Context, userID string) ([]Device, error)
	RevokeDevice(ctx context.Context, id string) (bool, error)
	RevokeAllDevicesForUser(ctx context.Context, userID, currentDeviceID string) (int64, error)
	UpdateLastSeen(ctx context.Context, id string) error
	SetDeviceOnline(ctx context.Context, id string, online bool) error
	MarkAllDevicesOfflineForUser(ctx context.Context, userID string) error
	BeginTx(ctx context.Context) (pgx.Tx, error)
}

// Repository implements RepositoryInterface using pgx.
type Repository struct {
	db *pgxpool.Pool
}

func NewRepository(db *pgxpool.Pool) *Repository {
	return &Repository{db: db}
}

func (r *Repository) RegisterDevice(ctx context.Context, device Device) (Device, error) {
	query := `
		INSERT INTO devices (id, user_id, device_id, session_id, device_name, device_type, capabilities, last_seen_at, online, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW(), true, NOW(), NOW())
		ON CONFLICT (user_id, device_id) DO UPDATE SET
			session_id   = EXCLUDED.session_id,
			device_name  = EXCLUDED.device_name,
			device_type  = EXCLUDED.device_type,
			online       = true,
			revoked_at   = NULL,
			last_seen_at = NOW(),
			updated_at   = NOW()
		RETURNING id, user_id, device_id, session_id, device_name, device_type, capabilities, last_seen_at, online, revoked_at, created_at, updated_at
	`
	var d Device
	err := r.db.QueryRow(ctx, query,
		uuid.NewString(),
		device.UserID,
		device.DeviceID,
		device.SessionID,
		device.DeviceName,
		device.DeviceType,
		device.Capabilities,
	).Scan(
		&d.ID, &d.UserID, &d.DeviceID, &d.SessionID, &d.DeviceName, &d.DeviceType, &d.Capabilities,
		&d.LastSeenAt, &d.Online, &d.RevokedAt, &d.CreatedAt, &d.UpdatedAt,
	)
	if err != nil {
		return Device{}, err
	}
	return d, nil
}

func (r *Repository) FindDeviceByID(ctx context.Context, id string) (Device, error) {
	query := `
		SELECT id, user_id, device_id, session_id, device_name, device_type, capabilities, last_seen_at, online, revoked_at, created_at, updated_at
		FROM devices WHERE id = $1
	`
	return r.scanDevice(r.db.QueryRow(ctx, query, id))
}

func (r *Repository) FindDeviceByDeviceID(ctx context.Context, userID, deviceID string) (Device, error) {
	query := `
		SELECT id, user_id, device_id, session_id, device_name, device_type, capabilities, last_seen_at, online, revoked_at, created_at, updated_at
		FROM devices WHERE user_id = $1 AND device_id = $2
	`
	return r.scanDevice(r.db.QueryRow(ctx, query, userID, deviceID))
}

func (r *Repository) ListDevicesForUser(ctx context.Context, userID string) ([]Device, error) {
	query := `
		SELECT id, user_id, device_id, session_id, device_name, device_type, capabilities, last_seen_at, online, revoked_at, created_at, updated_at
		FROM devices WHERE user_id = $1 AND revoked_at IS NULL
		ORDER BY updated_at DESC
	`
	rows, err := r.db.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var devices []Device
	for rows.Next() {
		var d Device
		if err := r.scanRow(rows, &d); err != nil {
			return nil, err
		}
		devices = append(devices, d)
	}
	return devices, rows.Err()
}

func (r *Repository) RevokeDevice(ctx context.Context, id string) (bool, error) {
	result, err := r.db.Exec(ctx, `
		UPDATE devices SET revoked_at = NOW(), online = false, updated_at = NOW()
		WHERE id = $1 AND revoked_at IS NULL
	`, id)
	if err != nil {
		return false, err
	}
	return result.RowsAffected() > 0, nil
}

func (r *Repository) RevokeAllDevicesForUser(ctx context.Context, userID, currentDeviceID string) (int64, error) {
	result, err := r.db.Exec(ctx, `
		UPDATE devices SET revoked_at = NOW(), online = false, updated_at = NOW()
		WHERE user_id = $1 AND revoked_at IS NULL AND device_id <> $2
	`, userID, currentDeviceID)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected(), nil
}

func (r *Repository) UpdateLastSeen(ctx context.Context, id string) error {
	_, err := r.db.Exec(ctx, `
		UPDATE devices SET last_seen_at = NOW(), updated_at = NOW()
		WHERE id = $1 AND revoked_at IS NULL
	`, id)
	return err
}

func (r *Repository) SetDeviceOnline(ctx context.Context, id string, online bool) error {
	_, err := r.db.Exec(ctx, `
		UPDATE devices SET online = $1, updated_at = NOW()
		WHERE id = $2 AND revoked_at IS NULL
	`, online, id)
	return err
}

func (r *Repository) MarkAllDevicesOfflineForUser(ctx context.Context, userID string) error {
	_, err := r.db.Exec(ctx, `
		UPDATE devices SET online = false, updated_at = NOW()
		WHERE user_id = $1 AND revoked_at IS NULL
	`, userID)
	return err
}

func (r *Repository) BeginTx(ctx context.Context) (pgx.Tx, error) {
	return r.db.Begin(ctx)
}

func (r *Repository) scanDevice(row pgx.Row) (Device, error) {
	var d Device
	if err := r.scanRow(row, &d); err != nil {
		return Device{}, err
	}
	return d, nil
}

func (r *Repository) scanRow(scanner interface {
	Scan(dest ...any) error
}, d *Device) error {
	var deviceName, deviceType, capabilities sql.NullString
	var lastSeenAt, revokedAt sql.NullTime
	if err := scanner.Scan(
		&d.ID, &d.UserID, &d.DeviceID, &d.SessionID, &deviceName, &deviceType, &capabilities,
		&lastSeenAt, &d.Online, &revokedAt, &d.CreatedAt, &d.UpdatedAt,
	); err != nil {
		return err
	}
	if deviceName.Valid {
		d.DeviceName = &deviceName.String
	}
	if deviceType.Valid {
		d.DeviceType = deviceType.String
	}
	if capabilities.Valid {
		d.Capabilities = &capabilities.String
	}
	if lastSeenAt.Valid {
		d.LastSeenAt = &lastSeenAt.Time
	}
	if revokedAt.Valid {
		d.RevokedAt = &revokedAt.Time
	}
	return nil
}

// Compile-time check that Repository implements RepositoryInterface.
var _ RepositoryInterface = (*Repository)(nil)
