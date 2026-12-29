package realtime

import (
	"context"
	"database/sql"
	"errors"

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
	FindDeviceByIDOrDeviceID(ctx context.Context, userID, idOrDeviceID string) (Device, error)
	ListDevicesForUser(ctx context.Context, userID string) ([]Device, error)
	UpdateDevice(ctx context.Context, userID, id string, name *string, deviceType *string) (Device, error)
	RevokeDevice(ctx context.Context, id string) (bool, error)
	RevokeAllDevicesForUser(ctx context.Context, userID, currentDeviceID string) (int64, error)
	RevokeAllOtherDevicesForUser(ctx context.Context, userID, currentDeviceID, currentSessionID string) ([]string, error)
	UpdateLastSeen(ctx context.Context, id string) error
	UpdateDeviceLastSeenByDeviceID(ctx context.Context, userID, deviceID string) error
	TouchSessionDevice(ctx context.Context, userID, sessionID string) (string, error)
	SetDeviceOnline(ctx context.Context, id string, online bool) error
	SetDeviceOnlineByDeviceID(ctx context.Context, userID, deviceID string, online bool) error
	MarkAllDevicesOfflineForUser(ctx context.Context, userID string) error
	MarkAllOtherDevicesOfflineForUser(ctx context.Context, userID, currentDeviceID, currentSessionID string) error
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
			device_name  = COALESCE(NULLIF(EXCLUDED.device_name, ''), devices.device_name),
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

	// Best-effort sync device metadata into auth_sessions so /sessions shows real names.
	if device.SessionID != "" {
		_, _ = r.db.Exec(ctx, `
			UPDATE auth_sessions
			SET device_id    = $1,
			    device_name  = COALESCE(NULLIF($2, ''), device_name),
			    platform     = COALESCE(NULLIF($3, ''), platform),
			    last_used_at = NOW()
			WHERE id = $4 AND user_id = $5
		`, device.DeviceID, derefString(device.DeviceName), device.DeviceType, device.SessionID, device.UserID)
	}

	return d, nil
}

func (r *Repository) FindDeviceByID(ctx context.Context, id string) (Device, error) {
	if _, err := uuid.Parse(id); err != nil {
		return Device{}, pgx.ErrNoRows
	}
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

func (r *Repository) FindDeviceByIDOrDeviceID(ctx context.Context, userID, idOrDeviceID string) (Device, error) {
	// Try matching by client device_id first (most common).
	d, err := r.FindDeviceByDeviceID(ctx, userID, idOrDeviceID)
	if err == nil {
		return d, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Device{}, err
	}
	// If it's a valid UUID, also try primary key id scoped strictly to userID.
	if _, parseErr := uuid.Parse(idOrDeviceID); parseErr != nil {
		return Device{}, pgx.ErrNoRows
	}
	query := `
		SELECT id, user_id, device_id, session_id, device_name, device_type, capabilities, last_seen_at, online, revoked_at, created_at, updated_at
		FROM devices WHERE user_id = $1 AND id = $2
	`
	return r.scanDevice(r.db.QueryRow(ctx, query, userID, idOrDeviceID))
}

func (r *Repository) ListDevicesForUser(ctx context.Context, userID string) ([]Device, error) {
	// Exclude devices whose backing auth session has been explicitly logged out,
	// revoked, or expired. Sessions marked revoked_reason = 'rotated' remain visible
	// so normal refresh-token rotation never drops an active device.
	query := `
		SELECT d.id, d.user_id, d.device_id, d.session_id, d.device_name, d.device_type,
		       d.capabilities, d.last_seen_at, d.online, d.revoked_at, d.created_at, d.updated_at
		FROM devices d
		LEFT JOIN auth_sessions s ON s.id = d.session_id
		WHERE d.user_id = $1
		  AND d.revoked_at IS NULL
		  AND (
			s.id IS NULL
			OR (s.revoked_at IS NULL AND s.expires_at > NOW())
			OR s.revoked_reason = 'rotated'
		  )
		ORDER BY COALESCE(d.last_seen_at, d.updated_at) DESC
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

func (r *Repository) UpdateDevice(ctx context.Context, userID, id string, name *string, deviceType *string) (Device, error) {
	query := `
		UPDATE devices
		SET device_name = COALESCE($3, device_name),
		    device_type = COALESCE($4, device_type),
		    updated_at  = NOW()
		WHERE user_id = $1 AND id = $2 AND revoked_at IS NULL
		RETURNING id, user_id, device_id, session_id, device_name, device_type, capabilities, last_seen_at, online, revoked_at, created_at, updated_at
	`
	d, err := r.scanDevice(r.db.QueryRow(ctx, query, userID, id, name, deviceType))
	if err != nil {
		return Device{}, err
	}
	// Best-effort sync renamed device back to auth_sessions.
	if d.SessionID != "" {
		_, _ = r.db.Exec(ctx, `
			UPDATE auth_sessions
			SET device_name = COALESCE($1, device_name),
			    platform    = COALESCE($2, platform)
			WHERE id = $3 AND user_id = $4
		`, name, deviceType, d.SessionID, userID)
	}
	return d, nil
}

func (r *Repository) RevokeDevice(ctx context.Context, id string) (bool, error) {
	if _, err := uuid.Parse(id); err != nil {
		return false, nil
	}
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

func (r *Repository) RevokeAllOtherDevicesForUser(ctx context.Context, userID, currentDeviceID, currentSessionID string) ([]string, error) {
	var sessionArg any
	if _, err := uuid.Parse(currentSessionID); err == nil {
		sessionArg = currentSessionID
	}
	rows, err := r.db.Query(ctx, `
		UPDATE devices
		SET revoked_at = NOW(), online = false, updated_at = NOW()
		WHERE user_id = $1
		  AND revoked_at IS NULL
		  AND ($2 = '' OR device_id <> $2)
		  AND ($3::uuid IS NULL OR session_id <> $3::uuid)
		RETURNING device_id
	`, userID, currentDeviceID, sessionArg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var revokedIDs []string
	for rows.Next() {
		var devID string
		if err := rows.Scan(&devID); err != nil {
			return nil, err
		}
		revokedIDs = append(revokedIDs, devID)
	}
	return revokedIDs, rows.Err()
}

func (r *Repository) UpdateLastSeen(ctx context.Context, id string) error {
	if _, err := uuid.Parse(id); err != nil {
		return nil
	}
	_, err := r.db.Exec(ctx, `
		UPDATE devices SET last_seen_at = NOW(), online = true, updated_at = NOW()
		WHERE id = $1 AND revoked_at IS NULL
	`, id)
	return err
}

func (r *Repository) UpdateDeviceLastSeenByDeviceID(ctx context.Context, userID, deviceID string) error {
	if userID == "" || deviceID == "" {
		return nil
	}
	_, err := r.db.Exec(ctx, `
		UPDATE devices SET last_seen_at = NOW(), online = true, updated_at = NOW()
		WHERE user_id = $1 AND device_id = $2 AND revoked_at IS NULL
	`, userID, deviceID)
	return err
}

func (r *Repository) TouchSessionDevice(ctx context.Context, userID, sessionID string) (string, error) {
	if userID == "" {
		return "", nil
	}
	if _, err := uuid.Parse(sessionID); err != nil {
		return "", nil
	}
	var deviceID string
	err := r.db.QueryRow(ctx, `
		UPDATE devices SET last_seen_at = NOW(), online = true, updated_at = NOW()
		WHERE user_id = $1 AND session_id = $2 AND revoked_at IS NULL
		RETURNING device_id
	`, userID, sessionID).Scan(&deviceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return deviceID, err
}

func (r *Repository) SetDeviceOnline(ctx context.Context, id string, online bool) error {
	if _, err := uuid.Parse(id); err != nil {
		return nil
	}
	_, err := r.db.Exec(ctx, `
		UPDATE devices SET online = $1, last_seen_at = CASE WHEN $1 THEN NOW() ELSE last_seen_at END, updated_at = NOW()
		WHERE id = $2 AND revoked_at IS NULL
	`, online, id)
	return err
}

func (r *Repository) SetDeviceOnlineByDeviceID(ctx context.Context, userID, deviceID string, online bool) error {
	if userID == "" || deviceID == "" {
		return nil
	}
	_, err := r.db.Exec(ctx, `
		UPDATE devices SET online = $1, last_seen_at = CASE WHEN $1 THEN NOW() ELSE last_seen_at END, updated_at = NOW()
		WHERE user_id = $2 AND device_id = $3 AND revoked_at IS NULL
	`, online, userID, deviceID)
	return err
}

func (r *Repository) MarkAllDevicesOfflineForUser(ctx context.Context, userID string) error {
	_, err := r.db.Exec(ctx, `
		UPDATE devices SET online = false, updated_at = NOW()
		WHERE user_id = $1 AND revoked_at IS NULL
	`, userID)
	return err
}

func (r *Repository) MarkAllOtherDevicesOfflineForUser(ctx context.Context, userID, currentDeviceID, currentSessionID string) error {
	var sessionArg any
	if _, err := uuid.Parse(currentSessionID); err == nil {
		sessionArg = currentSessionID
	}
	_, err := r.db.Exec(ctx, `
		UPDATE devices SET online = false, updated_at = NOW()
		WHERE user_id = $1
		  AND revoked_at IS NULL
		  AND ($2 = '' OR device_id <> $2)
		  AND ($3::uuid IS NULL OR session_id <> $3::uuid)
	`, userID, currentDeviceID, sessionArg)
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

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Compile-time check that Repository implements RepositoryInterface.
var _ RepositoryInterface = (*Repository)(nil)
