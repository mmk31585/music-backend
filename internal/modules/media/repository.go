package media

import (
	"context"
	"database/sql"

	catalogCommon "github.com/mmk31585/music-backend/internal/modules/catalog/common"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type Repository struct {
	db *sqlx.DB
}

func NewRepository(db *sqlx.DB) *Repository {
	return &Repository{db: db}
}

func normalizeStorageProvider(v string) string {
	if v == "" {
		return "local"
	}

	return v
}

func normalizeMetadata(v string) string {
	if v == "" {
		return "{}"
	}

	return v
}

func (r *Repository) Create(ctx context.Context, req CreateMediaRequest) (*MediaAsset, error) {
	var item MediaAsset

	err := r.db.GetContext(ctx, &item, `
		INSERT INTO media_assets (
			media_type,
			storage_provider,
			bucket,
			object_key,
			public_url,
			mime_type,
			file_size,
			checksum_sha256,
			duration_seconds,
			width,
			height,
			original_filename,
			metadata,
			created_by,
			status,
			idempotency_key
		)
		VALUES (
			$1,
			$2,
			$3,
			$4,
			$5,
			$6,
			$7,
			$8,
			$9,
			$10,
			$11,
			$12,
			$13::jsonb,
			$14,
			$15,
			$16
		)
		RETURNING
			id,
			media_type,
			storage_provider,
			bucket,
			object_key,
			public_url,
			mime_type,
			file_size,
			checksum_sha256,
			duration_seconds,
			width,
			height,
			original_filename,
			metadata::text AS metadata,
			track_id,
			created_by,
			created_at,
			updated_at,
			status,
			idempotency_key
	`,
		req.MediaType,
		normalizeStorageProvider(req.StorageProvider),
		req.Bucket,
		req.ObjectKey,
		req.PublicURL,
		req.MimeType,
		req.FileSize,
		req.ChecksumSHA256,
		req.DurationSeconds,
		req.Width,
		req.Height,
		req.OriginalFilename,
		normalizeMetadata(req.Metadata),
		req.CreatedBy,
		req.Status,
		req.IdempotencyKey,
	)
	if err != nil {
		return nil, catalogCommon.MapPGError(err)
	}

	return &item, nil
}

func (r *Repository) FindByChecksum(ctx context.Context, checksum string) (*MediaAsset, error) {
	var item MediaAsset

	err := r.db.GetContext(ctx, &item, `
		SELECT
			id,
			media_type,
			storage_provider,
			bucket,
			object_key,
			public_url,
			mime_type,
			file_size,
			checksum_sha256,
			duration_seconds,
			width,
			height,
			original_filename,
			metadata::text AS metadata,
			track_id,
			created_by,
			created_at,
			updated_at
		FROM media_assets
		WHERE checksum_sha256 = $1
		ORDER BY created_at DESC
		LIMIT 1
	`, checksum)

	if err == sql.ErrNoRows {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return &item, nil
}

func (r *Repository) FindByIdempotencyKey(ctx context.Context, key string) (*MediaAsset, error) {
	var item MediaAsset

	err := r.db.GetContext(ctx, &item, `
		SELECT
			id,
			media_type,
			storage_provider,
			bucket,
			object_key,
			public_url,
			mime_type,
			file_size,
			checksum_sha256,
			duration_seconds,
			width,
			height,
			original_filename,
			metadata::text AS metadata,
			track_id,
			created_by,
			created_at,
			updated_at,
			status,
			idempotency_key
		FROM media_assets
		WHERE idempotency_key = $1
	`, key)

	if err == sql.ErrNoRows {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return &item, nil
}

func (r *Repository) UpdateStatus(ctx context.Context, id uuid.UUID, status string) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE media_assets
		SET status = $2,
		    updated_at = NOW()
		WHERE id = $1
	`, id, status)
	if err != nil {
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if rows == 0 {
		return catalogCommon.ErrNotFound
	}

	return nil
}

func (r *Repository) FindOrphanedMedia(ctx context.Context, olderThanMinutes int) ([]MediaAsset, error) {
	var items []MediaAsset

	err := r.db.SelectContext(ctx, &items, `
		SELECT
			id,
			media_type,
			storage_provider,
			bucket,
			object_key,
			public_url,
			mime_type,
			file_size,
			checksum_sha256,
			duration_seconds,
			width,
			height,
			original_filename,
			metadata::text AS metadata,
			track_id,
			created_by,
			created_at,
			updated_at,
			status,
			idempotency_key
		FROM media_assets
		WHERE status IN ($1, $2)
		  AND created_at < NOW() - ($3 || ' minutes')::interval
		ORDER BY created_at ASC
	`, StatusPending, StatusDeleting, olderThanMinutes)
	if err != nil {
		return nil, err
	}

	return items, nil
}

func (r *Repository) List(ctx context.Context, limit, offset int) ([]MediaAsset, error) {
	var items []MediaAsset

	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}

	err := r.db.SelectContext(ctx, &items, `
		SELECT
			id,
			media_type,
			storage_provider,
			bucket,
			object_key,
			public_url,
			mime_type,
			file_size,
			checksum_sha256,
			duration_seconds,
			width,
			height,
			original_filename,
			metadata::text AS metadata,
			track_id,
			created_by,
			created_at,
			updated_at,
			status,
			idempotency_key
		FROM media_assets
		WHERE status = $3
		ORDER BY created_at DESC
		LIMIT $1 OFFSET $2
	`, limit, offset, StatusReady)
	if err != nil {
		return nil, err
	}

	return items, nil
}

func (r *Repository) Delete(ctx context.Context, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE media_assets
		SET status = $2,
		    updated_at = NOW()
		WHERE id = $1
	`, id, StatusDeleting)
	if err != nil {
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if rows == 0 {
		return catalogCommon.ErrNotFound
	}

	return nil
}

func (r *Repository) UpdateReady(ctx context.Context, id uuid.UUID, publicURL *string, checksumSHA256 *string, fileSize *int64) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE media_assets
		SET public_url = $2,
		    checksum_sha256 = $3,
		    file_size = $4,
		    status = $5,
		    updated_at = NOW()
		WHERE id = $1
	`, id, publicURL, checksumSHA256, fileSize, StatusReady)
	if err != nil {
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if rows == 0 {
		return catalogCommon.ErrNotFound
	}

	return nil
}

func (r *Repository) HardDelete(ctx context.Context, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM media_assets WHERE id = $1`, id)
	if err != nil {
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if rows == 0 {
		return catalogCommon.ErrNotFound
	}

	return nil
}

func (r *Repository) GetByID(ctx context.Context, id uuid.UUID) (*MediaAsset, error) {
	var item MediaAsset

	err := r.db.GetContext(ctx, &item, `
		SELECT
			id,
			media_type,
			storage_provider,
			bucket,
			object_key,
			public_url,
			mime_type,
			file_size,
			checksum_sha256,
			duration_seconds,
			width,
			height,
			original_filename,
			metadata::text AS metadata,
			track_id,
			created_by,
			created_at,
			updated_at
		FROM media_assets
		WHERE id = $1
	`, id)

	if err == sql.ErrNoRows {
		return nil, catalogCommon.ErrNotFound
	}

	if err != nil {
		return nil, err
	}

	return &item, nil
}
