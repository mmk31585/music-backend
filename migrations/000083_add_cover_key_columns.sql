-- +goose Up
-- +goose StatementBegin

-- Store stable object keys instead of expiring presigned S3 URLs.
-- Keys are signed at read time via storage.GetURL so covers never return 403 after TTL expires.
ALTER TABLE tracks
    ADD COLUMN IF NOT EXISTS cover_key TEXT NULL;

ALTER TABLE albums
    ADD COLUMN IF NOT EXISTS cover_key TEXT NULL;

ALTER TABLE artists
    ADD COLUMN IF NOT EXISTS image_key TEXT NULL;

-- Backfill tracks.cover_key from existing cover_url values.
-- Strips scheme, host, optional bucket path segment, and query string (e.g. ?X-Amz-Expires=...).
-- Only updates rows matching known storage prefixes; unparseable URLs are left untouched.
UPDATE tracks
SET cover_key = substring(
    regexp_replace(cover_url, '\?.*$', ''),
    '((?:catalog-external-images|catalog-covers|track-covers|album-covers|artist-images)/[^?#]+)$'
)
WHERE cover_key IS NULL
  AND cover_url IS NOT NULL
  AND cover_url <> ''
  AND substring(
    regexp_replace(cover_url, '\?.*$', ''),
    '((?:catalog-external-images|catalog-covers|track-covers|album-covers|artist-images)/[^?#]+)$'
  ) IS NOT NULL;

-- Backfill albums.cover_key from existing cover_url values.
UPDATE albums
SET cover_key = substring(
    regexp_replace(cover_url, '\?.*$', ''),
    '((?:catalog-external-images|catalog-covers|track-covers|album-covers|artist-images)/[^?#]+)$'
)
WHERE cover_key IS NULL
  AND cover_url IS NOT NULL
  AND cover_url <> ''
  AND substring(
    regexp_replace(cover_url, '\?.*$', ''),
    '((?:catalog-external-images|catalog-covers|track-covers|album-covers|artist-images)/[^?#]+)$'
  ) IS NOT NULL;

-- Backfill artists.image_key from existing image_url values.
UPDATE artists
SET image_key = substring(
    regexp_replace(image_url, '\?.*$', ''),
    '((?:catalog-external-images|catalog-covers|track-covers|album-covers|artist-images)/[^?#]+)$'
)
WHERE image_key IS NULL
  AND image_url IS NOT NULL
  AND image_url <> ''
  AND substring(
    regexp_replace(image_url, '\?.*$', ''),
    '((?:catalog-external-images|catalog-covers|track-covers|album-covers|artist-images)/[^?#]+)$'
  ) IS NOT NULL;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE artists DROP COLUMN IF EXISTS image_key;
ALTER TABLE albums DROP COLUMN IF EXISTS cover_key;
ALTER TABLE tracks DROP COLUMN IF EXISTS cover_key;

-- +goose StatementEnd
