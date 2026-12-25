package finalization

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"go.uber.org/zap"
	"golang.org/x/image/draw"

	"github.com/mmk31585/music-backend/internal/modules/catalog/common"
	"github.com/mmk31585/music-backend/internal/pkg/audioinfo"
	platformstorage "github.com/mmk31585/music-backend/internal/platform/storage"
)

const (
	CatalogAudioDir     = "catalog-audio"
	CatalogCoverDir     = "catalog-covers"
	CatalogExternImages = "catalog-external-images"
)

type FinalizeResult struct {
	ArtistID      string `json:"artistId"`
	AlbumID       string `json:"albumId,omitempty"`
	TrackID       string `json:"trackId"`
	AudioURL      string `json:"audioUrl"`
	CoverURL      string `json:"coverUrl,omitempty"`
	CoverThumbURL string `json:"coverThumbUrl,omitempty"`
	CoverMedURL   string `json:"coverMedUrl,omitempty"`
}

type DraftMetadata struct {
	Artist  ArtistMeta   `json:"artist,omitempty"` // DEPRECATED: use Artists
	Artists []ArtistMeta `json:"artists,omitempty"`
	Album   AlbumMeta    `json:"album"`
	Track   TrackMeta    `json:"track"`
}

// PrimaryArtist returns the primary artist from Artists[0], or falls back
// to the deprecated singular Artist field for backward compatibility.
func (d *DraftMetadata) PrimaryArtist() *ArtistMeta {
	if len(d.Artists) > 0 {
		return &d.Artists[0]
	}
	if d.Artist.Name != "" {
		return &d.Artist
	}
	return nil
}

// AllArtists returns the complete artist list. Falls back to the deprecated
// singular Artist field wrapped as a single-element slice.
func (d *DraftMetadata) AllArtists() []ArtistMeta {
	if len(d.Artists) > 0 {
		return d.Artists
	}
	if d.Artist.Name != "" {
		return []ArtistMeta{d.Artist}
	}
	return nil
}

type ArtistMeta struct {
	Action          string `json:"action"`
	ExistingID      string `json:"existingId,omitempty"`
	Name            string `json:"name"`
	Bio             string `json:"bio,omitempty"`
	ImageURL        string `json:"imageUrl,omitempty"`
	ImageKey        string `json:"imageKey,omitempty"`
	Country         string `json:"country,omitempty"`
	MusicBrainzMBID string `json:"musicbrainzMbid,omitempty"`
}

type AlbumMeta struct {
	Action               string `json:"action"`
	ExistingID           string `json:"existingId,omitempty"`
	Title                string `json:"title"`
	ReleaseYear          int    `json:"releaseYear,omitempty"`
	Genre                string `json:"genre,omitempty"`
	CoverURL             string `json:"coverUrl,omitempty"`
	CoverKey             string `json:"coverKey,omitempty"`
	MusicBrainzReleaseID string `json:"musicbrainzReleaseId,omitempty"`
}

type TrackMeta struct {
	Title             string `json:"title"`
	TrackNumber       int    `json:"trackNumber,omitempty"`
	DurationSeconds   int    `json:"durationSeconds"`
	Genre             string `json:"genre,omitempty"`
	Lyrics            string `json:"lyrics,omitempty"`
	Language          string `json:"language,omitempty"`
	Explicit          bool   `json:"explicit"`
	SpotifyPreviewURL string `json:"spotifyPreviewUrl,omitempty"`
	CoverURL          string `json:"coverUrl,omitempty"`
}

type DraftRef struct {
	ID        string
	Status    string
	FinalMeta string
	FilePath  string
	Format    string
}

type AssetRef struct {
	AssetType string
	URL       string
}

type Service struct {
	db      *sqlx.DB
	storage platformstorage.Storage
	logger  *zap.Logger
}

func NewService(db *sqlx.DB, storage platformstorage.Storage, logger *zap.Logger) *Service {
	return &Service{db: db, storage: storage, logger: logger}
}

type extractedMeta struct {
	Lyrics   string  `json:"lyrics"`
	Duration float64 `json:"duration"`
}

func extractDurationFromStorage(ctx context.Context, st platformstorage.Storage, key string) int {
	rc, err := st.GetObject(ctx, key)
	if err != nil {
		return 0
	}
	defer func() { _ = rc.Close() }()

	if rs, ok := rc.(io.ReadSeeker); ok {
		if info, err := audioinfo.Extract(rs); err == nil && info != nil && info.Duration > 0 {
			return int(math.Round(info.Duration))
		}
		return 0
	}

	data, err := io.ReadAll(io.LimitReader(rc, 32*1024*1024))
	if err != nil || len(data) == 0 {
		return 0
	}
	if info, err := audioinfo.Extract(bytes.NewReader(data)); err == nil && info != nil && info.Duration > 0 {
		return int(math.Round(info.Duration))
	}
	return 0
}

func (s *Service) Finalize(ctx context.Context, draftID, draftStatus, draftFilepath, draftFormat, finalMetaJSON string, extractedMetaJSON ...string) (*FinalizeResult, error) {
	if draftStatus != "accepted" {
		return nil, fmt.Errorf("draft must be in accepted status, got %s", draftStatus)
	}
	if finalMetaJSON == "" {
		return nil, fmt.Errorf("draft has no final metadata")
	}

	var final DraftMetadata
	if err := json.Unmarshal([]byte(finalMetaJSON), &final); err != nil {
		return nil, fmt.Errorf("unmarshal final metadata: %w", err)
	}

	// Fall back to embedded lyrics/duration from extracted metadata if missing in final metadata
	if (final.Track.Lyrics == "" || final.Track.DurationSeconds <= 0) && len(extractedMetaJSON) > 0 && extractedMetaJSON[0] != "" {
		var ext extractedMeta
		if err := json.Unmarshal([]byte(extractedMetaJSON[0]), &ext); err == nil {
			if final.Track.Lyrics == "" && ext.Lyrics != "" {
				final.Track.Lyrics = ext.Lyrics
				s.logger.Info("lyrics extracted from embedded metadata",
					zap.String("draft_id", draftID),
				)
			}
			if final.Track.DurationSeconds <= 0 && ext.Duration > 0 {
				final.Track.DurationSeconds = int(math.Round(ext.Duration))
			}
		}
	}

	// If duration is still 0, extract it directly from the uploaded audio file in storage.
	if final.Track.DurationSeconds <= 0 && draftFilepath != "" && s.storage != nil {
		if dur := extractDurationFromStorage(ctx, s.storage, draftFilepath); dur > 0 {
			final.Track.DurationSeconds = dur
			s.logger.Info("duration extracted from audio file during finalization",
				zap.String("draft_id", draftID),
				zap.Int("duration_seconds", dur),
			)
		}
	}

	allArtists := final.AllArtists()
	if len(allArtists) == 0 {
		return nil, fmt.Errorf("no artist metadata found in draft")
	}

	// Re-host external images for all artists, preferring local assets
	assets, err := s.getAssetsByDraftID(ctx, draftID)
	if err != nil {
		return nil, fmt.Errorf("get assets: %w", err)
	}

	assetArtistImage := assetByType(assets, "artist_image")
	assetAlbumCover := assetByType(assets, "album_cover")
	assetTrackCover := assetByType(assets, "cover", "track_cover")

	for i := range allArtists {
		if i == 0 && allArtists[i].ImageURL == "" && assetArtistImage != "" {
			allArtists[i].ImageURL = assetArtistImage
		}
		if allArtists[i].ImageKey == "" && allArtists[i].ImageURL != "" {
			if key := platformstorage.ExtractCoverObjectKey(allArtists[i].ImageURL); key != "" {
				allArtists[i].ImageKey = key
				allArtists[i].ImageURL = ""
			}
		}
		if allArtists[i].ImageURL != "" && s.isExternalURL(allArtists[i].ImageURL) {
			if rehostedKey, err := s.rehostExternalImage(ctx, allArtists[i].ImageURL, draftID, fmt.Sprintf("artist_%d", i)); err != nil {
				s.logger.Warn("failed to re-host artist image", zap.Int("index", i), zap.Error(err))
			} else {
				allArtists[i].ImageKey = rehostedKey
				allArtists[i].ImageURL = ""
			}
		}
	}

	if final.Album.CoverURL == "" && assetAlbumCover != "" {
		final.Album.CoverURL = assetAlbumCover
	}
	if final.Track.CoverURL == "" && assetTrackCover != "" {
		final.Track.CoverURL = assetTrackCover
	}

	// Re-host external images for album and track (storing stable object keys, never presigned URLs)
	if final.Album.CoverKey == "" && final.Album.CoverURL != "" {
		if key := platformstorage.ExtractCoverObjectKey(final.Album.CoverURL); key != "" {
			final.Album.CoverKey = key
			final.Album.CoverURL = ""
		}
	}
	if final.Album.CoverURL != "" && s.isExternalURL(final.Album.CoverURL) {
		if rehostedKey, err := s.rehostExternalImage(ctx, final.Album.CoverURL, draftID, "album"); err != nil {
			s.logger.Warn("failed to re-host album cover", zap.Error(err))
		} else {
			final.Album.CoverKey = rehostedKey
			final.Album.CoverURL = ""
		}
	}

	trackCoverKey := platformstorage.ExtractCoverObjectKey(final.Track.CoverURL)
	if trackCoverKey != "" {
		final.Track.CoverURL = ""
	}
	if final.Track.CoverURL != "" && s.isExternalURL(final.Track.CoverURL) {
		if rehostedKey, err := s.rehostExternalImage(ctx, final.Track.CoverURL, draftID, "track"); err != nil {
			s.logger.Warn("failed to re-host track cover", zap.Error(err))
		} else {
			trackCoverKey = rehostedKey
			final.Track.CoverURL = ""
		}
	}

	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Upsert all artists, collect their IDs
	artistIDs := make([]uuid.UUID, len(allArtists))
	for i := range allArtists {
		id, err := s.upsertArtistTx(ctx, tx, &allArtists[i])
		if err != nil {
			return nil, fmt.Errorf("artist[%d]: %w", i, err)
		}
		artistIDs[i] = id
		s.logger.Info("artist resolved",
			zap.Int("index", i),
			zap.String("artist_id", id.String()),
			zap.String("name", allArtists[i].Name),
		)
	}

	primaryArtistID := artistIDs[0]

	var albumID uuid.UUID
	if final.Album.Action != "skip" {
		albumID, err = s.upsertAlbumTx(ctx, tx, &final.Album, primaryArtistID)
		if err != nil {
			return nil, fmt.Errorf("album: %w", err)
		}
		s.logger.Info("album resolved", zap.String("album_id", albumID.String()))
	}

	trackCoverURL := final.Track.CoverURL

	audioKey := draftFilepath
	lastSlash := strings.LastIndex(audioKey, "/")
	audioFilename := audioKey
	if lastSlash != -1 {
		audioFilename = audioKey[lastSlash+1:]
	}
	dstAudioKey := fmt.Sprintf("%s/%s/%s", CatalogAudioDir, primaryArtistID.String(), audioFilename)

	if err := s.storage.Copy(ctx, audioKey, dstAudioKey); err != nil {
		return nil, fmt.Errorf("copy audio: %w", err)
	}

	copiedKeys := []string{dstAudioKey}
	defer func() {
		if err != nil {
			for _, key := range copiedKeys {
				if delErr := s.storage.Delete(ctx, key); delErr != nil {
					s.logger.Warn("failed to clean up copied file", zap.String("key", key), zap.Error(delErr))
				}
			}
		}
	}()

	audioURL, err := s.storage.GetURL(ctx, dstAudioKey)
	if err != nil {
		return nil, fmt.Errorf("audio url: %w", err)
	}

	result := &FinalizeResult{
		ArtistID: primaryArtistID.String(),
	}
	if albumID != uuid.Nil {
		result.AlbumID = albumID.String()
	}

	// Copy and resize track cover from the first matching asset.
	// Store the object key (dstCoverKey), never a presigned URL.
	// Missing cover sources (NoSuchKey / ErrNotFound) are treated as a normal fallback.
	for _, asset := range assets {
		if asset.AssetType != "cover" && asset.AssetType != "track_cover" {
			continue
		}
		coverKey := extractStorageKey(asset.URL, s.getBaseURLPrefix(ctx))
		if idx := strings.LastIndex(coverKey, "."); idx != -1 {
			ext := coverKey[idx:]
			baseCoverKey := fmt.Sprintf("%s/%s/cover", CatalogCoverDir, albumID.String())

			dstCoverKey := baseCoverKey + ext
			if err := s.storage.Copy(ctx, coverKey, dstCoverKey); err != nil {
				if isNotFoundStorageErr(err) {
					s.logger.Info("cover art source missing; using fallback cover",
						zap.String("src", coverKey),
						zap.String("fallback_key", trackCoverKey),
					)
				} else {
					s.logger.Warn("failed to copy cover art", zap.String("src", coverKey), zap.Error(err))
				}
			} else {
				copiedKeys = append(copiedKeys, dstCoverKey)
				trackCoverKey = dstCoverKey
				trackCoverURL = ""
			}

			coverData, err := s.storage.Get(ctx, coverKey)
			if err == nil && len(coverData) > 0 {
				thumbURL, medURL, resizeErr := s.resizeAndStoreCover(ctx, coverData, ext, baseCoverKey)
				if resizeErr != nil {
					s.logger.Warn("cover resize failed", zap.Error(resizeErr))
				} else {
					result.CoverThumbURL = thumbURL
					result.CoverMedURL = medURL
					if thumbURL != "" {
						thumbKey := extractStorageKey(thumbURL, s.getBaseURLPrefix(ctx))
						copiedKeys = append(copiedKeys, thumbKey)
					}
					if medURL != "" {
						medKey := extractStorageKey(medURL, s.getBaseURLPrefix(ctx))
						copiedKeys = append(copiedKeys, medKey)
					}
				}
			}
		} else {
			srcCoverKey := coverKey
			dstCoverKey := fmt.Sprintf("%s/%s/cover.jpg", CatalogCoverDir, albumID.String())
			if srcCoverKey == "" || srcCoverKey == dstCoverKey {
				s.logger.Info("skipping cover art copy: invalid or identical source/destination key", zap.String("src", srcCoverKey))
			} else if err := s.storage.Copy(ctx, srcCoverKey, dstCoverKey); err != nil {
				if isNotFoundStorageErr(err) {
					s.logger.Info("cover art source missing; using fallback cover",
						zap.String("src", srcCoverKey),
						zap.String("fallback_key", trackCoverKey),
					)
				} else {
					s.logger.Warn("failed to copy cover art", zap.String("src", srcCoverKey), zap.Error(err))
				}
			} else {
				copiedKeys = append(copiedKeys, dstCoverKey)
				trackCoverKey = dstCoverKey
				trackCoverURL = ""
			}
		}
		break
	}

	// Never persist expiring presigned URLs into tracks.cover_url.
	if platformstorage.IsPresignedURL(trackCoverURL) {
		if trackCoverKey == "" {
			trackCoverKey = platformstorage.ExtractCoverObjectKey(trackCoverURL)
		}
		trackCoverURL = ""
	}

	explicit := final.Track.Explicit
	trackNumber := 1
	if final.Track.TrackNumber > 0 {
		trackNumber = final.Track.TrackNumber
	}

	genres := splitGenres(final.Track.Genre)
	genreIDs, err := s.ensureGenresTx(ctx, tx, genres)
	if err != nil {
		return nil, fmt.Errorf("genres: %w", err)
	}

	var albumIDPtr *uuid.UUID
	if albumID != uuid.Nil {
		albumIDPtr = &albumID
	}

	trackID, err := s.insertTrackTx(ctx, tx, insertTrackParams{
		Title:           final.Track.Title,
		ArtistID:        primaryArtistID,
		ArtistIDs:       artistIDs,
		AlbumID:         albumIDPtr,
		DurationSeconds: final.Track.DurationSeconds,
		TrackNumber:     trackNumber,
		Explicit:        explicit,
		AudioURL:        audioURL,
		CoverURL:        trackCoverURL,
		CoverKey:        trackCoverKey,
		GenreIDs:        genreIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("track: %w", err)
	}
	s.logger.Info("track created", zap.String("track_id", trackID.String()))

	if final.Track.Lyrics != "" {
		// Convert plain lyrics to approximate LRC when we have duration
		if !looksLikeLRC(final.Track.Lyrics) && final.Track.DurationSeconds > 0 {
			lrc := plainToApproximateLRC(final.Track.Lyrics, final.Track.DurationSeconds)
			if lrc != "" {
				final.Track.Lyrics = lrc
				s.logger.Info("converted plain lyrics to approximate LRC",
					zap.String("track_id", trackID.String()),
					zap.Int("duration", final.Track.DurationSeconds))
			}
		}

		lyricsType := "plain"
		if looksLikeLRC(final.Track.Lyrics) {
			lyricsType = "lrc"
		}
		lyricsLang := detectLyricsLanguage(final.Track.Language, final.Track.Lyrics)
		if err := s.insertLyricsTx(ctx, tx, trackID, lyricsLang, lyricsType, final.Track.Lyrics); err != nil {
			return nil, fmt.Errorf("lyrics: %w", err)
		}
		s.logger.Info("lyrics inserted", zap.String("track_id", trackID.String()), zap.String("type", lyricsType), zap.String("language", lyricsLang))
	}

	if err := s.updateDraftResultTx(ctx, tx, draftID, primaryArtistID, albumID, trackID); err != nil {
		return nil, fmt.Errorf("update draft: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}

	result.AudioURL = audioURL
	result.CoverURL = platformstorage.ResolveCoverURL(ctx, s.storage, trackCoverKey, trackCoverURL)
	result.TrackID = trackID.String()

	return result, nil
}

type insertTrackParams struct {
	Title           string
	ArtistID        uuid.UUID   // Primary artist
	ArtistIDs       []uuid.UUID // All artists (primary + featured)
	AlbumID         *uuid.UUID
	DurationSeconds int
	TrackNumber     int
	Explicit        bool
	AudioURL        string
	CoverURL        string
	CoverKey        string
	GenreIDs        []uuid.UUID
}

func (s *Service) generateUniqueSlug(ctx context.Context, tx *sqlx.Tx, artistID uuid.UUID, baseSlug string) (string, error) {
	rows, err := tx.QueryxContext(ctx, `SELECT slug FROM tracks WHERE artist_id = $1 AND slug LIKE $2`, artistID, baseSlug+"%")
	if err != nil {
		return "", err
	}
	defer rows.Close()

	existing := make(map[string]bool)
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return "", err
		}
		existing[s] = true
	}
	if err := rows.Err(); err != nil {
		return "", err
	}

	if !existing[baseSlug] {
		return baseSlug, nil
	}

	for n := 2; n <= 1000; n++ {
		candidate := fmt.Sprintf("%s-%d", baseSlug, n)
		if !existing[candidate] {
			return candidate, nil
		}
	}

	return "", fmt.Errorf("unable to generate unique slug for %q: too many collisions", baseSlug)
}

func (s *Service) insertTrackTx(ctx context.Context, tx *sqlx.Tx, p insertTrackParams) (uuid.UUID, error) {
	baseSlug := common.Slugify(p.Title)
	slug, err := s.generateUniqueSlug(ctx, tx, p.ArtistID, baseSlug)
	if err != nil {
		return uuid.Nil, fmt.Errorf("generate track slug: %w", err)
	}

	var trackID uuid.UUID
	err = tx.GetContext(ctx, &trackID, `
		INSERT INTO tracks (
			artist_id, album_id, title, slug,
			duration_seconds, track_number, explicit,
			audio_url, cover_url, cover_key, is_public, status, published_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, TRUE, 'published', NOW())
		RETURNING id
	`,
		p.ArtistID,
		p.AlbumID,
		p.Title,
		slug,
		p.DurationSeconds,
		p.TrackNumber,
		p.Explicit,
		p.AudioURL,
		strPtr(p.CoverURL),
		strPtr(p.CoverKey),
	)
	if err != nil {
		return uuid.Nil, common.MapPGError(err)
	}

	// Insert all artists into track_artists (primary + any featured)
	artistValues := make([]string, 0, len(p.ArtistIDs))
	artistArgs := []any{trackID}
	for i, aid := range p.ArtistIDs {
		role := "featured"
		position := i + 1
		if i == 0 {
			role = "primary"
		}
		baseArgIdx := i * 3
		artistValues = append(artistValues,
			fmt.Sprintf("($1, $%d, $%d, $%d)", baseArgIdx+2, baseArgIdx+3, baseArgIdx+4))
		artistArgs = append(artistArgs, aid, role, position)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`
		INSERT INTO track_artists (track_id, artist_id, role, position)
		VALUES %s
		ON CONFLICT DO NOTHING
	`, strings.Join(artistValues, ", ")), artistArgs...); err != nil {
		return uuid.Nil, common.MapPGError(err)
	}

	if len(p.GenreIDs) > 0 {
		values := make([]string, 0, len(p.GenreIDs))
		args := []any{trackID}
		for i, gid := range p.GenreIDs {
			values = append(values, fmt.Sprintf("($1, $%d)", i+2))
			args = append(args, gid)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`
			INSERT INTO track_genres (track_id, genre_id)
			VALUES %s
			ON CONFLICT DO NOTHING
		`, strings.Join(values, ", ")), args...); err != nil {
			return uuid.Nil, common.MapPGError(err)
		}
	}

	return trackID, nil
}

func (s *Service) upsertArtistTx(ctx context.Context, tx *sqlx.Tx, meta *ArtistMeta) (uuid.UUID, error) {
	if meta.Action == "link" && meta.ExistingID != "" {
		uid, err := common.ParseUUID(meta.ExistingID)
		if err != nil {
			return uuid.Nil, fmt.Errorf("invalid existing artist ID: %w", err)
		}
		return uid, nil
	}

	imageKey := meta.ImageKey
	imageURL := meta.ImageURL
	if imageKey == "" && platformstorage.IsPresignedURL(imageURL) {
		imageKey = platformstorage.ExtractCoverObjectKey(imageURL)
	}
	if platformstorage.IsPresignedURL(imageURL) {
		imageURL = ""
	}

	slug := common.Slugify(meta.Name)
	var artistID uuid.UUID
	err := tx.GetContext(ctx, &artistID, `
		INSERT INTO artists (name, slug, bio, image_url, image_key, country)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (slug) DO UPDATE SET
			name = EXCLUDED.name,
			image_key = COALESCE(EXCLUDED.image_key, artists.image_key)
		RETURNING id
	`,
		meta.Name,
		slug,
		strPtr(meta.Bio),
		strPtr(imageURL),
		strPtr(imageKey),
		strPtr(meta.Country),
	)
	if err != nil {
		return uuid.Nil, common.MapPGError(err)
	}
	return artistID, nil
}

func (s *Service) upsertAlbumTx(ctx context.Context, tx *sqlx.Tx, meta *AlbumMeta, artistID uuid.UUID) (uuid.UUID, error) {
	if meta.Action == "link" && meta.ExistingID != "" {
		uid, err := common.ParseUUID(meta.ExistingID)
		if err != nil {
			return uuid.Nil, fmt.Errorf("invalid existing album ID: %w", err)
		}
		return uid, nil
	}

	slug := common.Slugify(meta.Title)
	albumType := "album"

	var releaseDate interface{}
	if meta.ReleaseYear > 0 {
		rd := time.Date(meta.ReleaseYear, 1, 1, 0, 0, 0, 0, time.UTC)
		releaseDate = &rd
	}

	coverKey := meta.CoverKey
	coverURL := meta.CoverURL
	if coverKey == "" && platformstorage.IsPresignedURL(coverURL) {
		coverKey = platformstorage.ExtractCoverObjectKey(coverURL)
	}
	if platformstorage.IsPresignedURL(coverURL) {
		coverURL = ""
	}

	var albumID uuid.UUID
	err := tx.GetContext(ctx, &albumID, `
		INSERT INTO albums (artist_id, title, slug, cover_url, cover_key, release_date, album_type)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (artist_id, slug) DO UPDATE SET
			title = EXCLUDED.title,
			cover_url = COALESCE(EXCLUDED.cover_url, albums.cover_url),
			cover_key = COALESCE(EXCLUDED.cover_key, albums.cover_key),
			release_date = COALESCE(EXCLUDED.release_date, albums.release_date)
		RETURNING id
	`,
		artistID,
		meta.Title,
		slug,
		strPtr(coverURL),
		strPtr(coverKey),
		releaseDate,
		albumType,
	)
	if err != nil {
		return uuid.Nil, common.MapPGError(err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO album_artists (album_id, artist_id, role, position)
		VALUES ($1, $2, 'primary', 1)
		ON CONFLICT DO NOTHING
	`, albumID, artistID); err != nil {
		return uuid.Nil, common.MapPGError(err)
	}

	return albumID, nil
}

func (s *Service) ensureGenresTx(ctx context.Context, tx *sqlx.Tx, names []string) ([]uuid.UUID, error) {
	if len(names) == 0 {
		return nil, nil
	}
	seenSlugs := make(map[string]bool, len(names))
	seenNames := make(map[string]bool, len(names))
	values := make([]string, 0, len(names))
	slugArgs := make([]any, 0, len(names)*3)
	namePlaceholders := make([]string, 0, len(names))
	slugPlaceholders := make([]string, 0, len(names))
	idx := 0
	for _, rawName := range names {
		name := strings.TrimSpace(rawName)
		slug := genreSlug(name)
		if name == "" || slug == "" || seenSlugs[slug] || seenNames[strings.ToLower(name)] {
			continue
		}
		seenSlugs[slug] = true
		seenNames[strings.ToLower(name)] = true
		pID := idx*3 + 1
		pName := idx*3 + 2
		pSlug := idx*3 + 3
		values = append(values, fmt.Sprintf("($%d, $%d, $%d)", pID, pName, pSlug))
		namePlaceholders = append(namePlaceholders, fmt.Sprintf("$%d", pName))
		slugPlaceholders = append(slugPlaceholders, fmt.Sprintf("$%d", pSlug))
		slugArgs = append(slugArgs, uuid.New(), name, slug)
		idx++
	}
	if len(values) == 0 {
		return nil, nil
	}
	var ids []uuid.UUID
	// ON CONFLICT DO NOTHING handles conflicts on BOTH `slug` and `name` (genres_name_key),
	// and UNION deduplicates rows matching either slug or name.
	err := tx.SelectContext(ctx, &ids, fmt.Sprintf(`
		WITH new_ids AS (
			INSERT INTO genres (id, name, slug)
			VALUES %s
			ON CONFLICT DO NOTHING
			RETURNING id
		)
		SELECT id FROM new_ids
		UNION
		SELECT id FROM genres WHERE slug IN (%s) OR name IN (%s)
	`, strings.Join(values, ", "), strings.Join(slugPlaceholders, ", "), strings.Join(namePlaceholders, ", ")), slugArgs...)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("expected at least 1 genre id for %d genres, got 0", len(values))
	}
	return ids, nil
}

func (s *Service) ensureGenreTx(ctx context.Context, tx *sqlx.Tx, name string) (uuid.UUID, error) {
	name = strings.TrimSpace(name)
	slug := genreSlug(name)

	var id uuid.UUID
	err := tx.GetContext(ctx, &id, `SELECT id FROM genres WHERE slug = $1 OR name = $2 LIMIT 1`, slug, name)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return uuid.Nil, err
	}

	err = tx.GetContext(ctx, &id, `
		INSERT INTO genres (id, name, slug)
		VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING
		RETURNING id
	`, uuid.New(), name, slug)
	if err == sql.ErrNoRows {
		// Concurrent insert or name/slug conflict: re-fetch existing row
		err = tx.GetContext(ctx, &id, `SELECT id FROM genres WHERE slug = $1 OR name = $2 LIMIT 1`, slug, name)
	}
	if err != nil {
		return uuid.Nil, common.MapPGError(err)
	}
	return id, nil
}

func (s *Service) updateDraftResultTx(ctx context.Context, tx *sqlx.Tx, draftID string, artistID, albumID, trackID uuid.UUID) error {
	var albumIDArg interface{}
	if albumID != uuid.Nil {
		albumIDArg = albumID
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE ingestion_drafts
		SET status = $1, artist_id = $2, album_id = $3, track_id = $4, updated_at = NOW()
		WHERE id = $5
	`, "published", artistID, albumIDArg, trackID, draftID)
	return err
}

type draftAsset struct {
	AssetType string `db:"asset_type"`
	URL       string `db:"url"`
}

func (s *Service) getAssetsByDraftID(ctx context.Context, draftID string) ([]draftAsset, error) {
	var assets []draftAsset
	err := s.db.SelectContext(ctx, &assets, `
		SELECT asset_type, url
		FROM ingestion_draft_assets
		WHERE draft_id = $1
		ORDER BY created_at ASC
	`, draftID)
	return assets, err
}

func (s *Service) getBaseURLPrefix(ctx context.Context) string {
	rawURL, err := s.storage.GetURL(ctx, "")
	if err != nil {
		return ""
	}
	if idx := strings.IndexByte(rawURL, '?'); idx != -1 {
		rawURL = rawURL[:idx]
	}
	return strings.TrimSuffix(rawURL, "/")
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

var (
	genreSplitRe       = regexp.MustCompile(`[,،;/\\|•]+`)
	id3v1GenrePrefixRe = regexp.MustCompile(`^\(\d{1,3}\)\s*`)
)

func splitGenres(genre string) []string {
	genre = strings.TrimSpace(genre)
	if genre == "" {
		return nil
	}
	genre = id3v1GenrePrefixRe.ReplaceAllString(genre, "")
	parts := genreSplitRe.Split(genre, -1)
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = normalizeGenreName(p)
		if p == "" {
			continue
		}
		slug := common.Slugify(p)
		if slug == "" || seen[slug] {
			continue
		}
		seen[slug] = true
		out = append(out, p)
	}
	return out
}

func genreSlug(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "r&b", "rnb", "r & b", "rhythm and blues":
		return "rnb"
	default:
		return common.Slugify(name)
	}
}

func normalizeGenreName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = strings.Join(strings.Fields(s), " ")
	switch strings.ToLower(s) {
	case "hip hop", "hip-hop", "hiphop":
		return "Hip-Hop"
	case "r&b", "rnb", "r & b", "rhythm and blues":
		return "R&B"
	case "هیپ هاپ", "هیپ‌هاپ":
		return "هیپ‌هاپ"
	default:
		return s
	}
}

func assetByType(assets []draftAsset, types ...string) string {
	for _, asset := range assets {
		for _, t := range types {
			if asset.AssetType == t {
				return asset.URL
			}
		}
	}
	return ""
}

func extractStorageKey(rawURL, baseURL string) string {
	if idx := strings.IndexByte(rawURL, '?'); idx != -1 {
		rawURL = rawURL[:idx]
	}
	key := strings.TrimPrefix(rawURL, baseURL+"/")
	key = strings.TrimPrefix(key, "/")
	return key
}

const (
	coverThumbSize = 100
	coverMedSize   = 300
)

func (s *Service) resizeAndStoreCover(ctx context.Context, data []byte, ext, baseKey string) (thumbURL, medURL string, err error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", "", fmt.Errorf("decode cover: %w", err)
	}

	bounds := src.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()

	if w <= coverMedSize && h <= coverMedSize {
		return "", "", nil
	}

	if w > coverThumbSize || h > coverThumbSize {
		thumbKey := baseKey + "_thumb" + ext
		thumb := image.NewRGBA(image.Rect(0, 0, coverThumbSize, coverThumbSize))
		draw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), src, bounds, draw.Src, nil)
		if uErr := s.uploadImage(ctx, thumbKey, thumb); uErr != nil {
			s.logger.Warn("failed to upload thumb cover", zap.Error(uErr))
		} else {
			if tURL, tErr := s.storage.GetURL(ctx, thumbKey); tErr == nil {
				thumbURL = tURL
			}
		}
	}

	if w > coverMedSize || h > coverMedSize {
		medKey := baseKey + "_med" + ext
		med := image.NewRGBA(image.Rect(0, 0, coverMedSize, coverMedSize))
		draw.ApproxBiLinear.Scale(med, med.Bounds(), src, bounds, draw.Src, nil)
		if uErr := s.uploadImage(ctx, medKey, med); uErr != nil {
			s.logger.Warn("failed to upload med cover", zap.Error(uErr))
		} else {
			if mURL, mErr := s.storage.GetURL(ctx, medKey); mErr == nil {
				medURL = mURL
			}
		}
	}

	return thumbURL, medURL, nil
}

func (s *Service) uploadImage(ctx context.Context, key string, img image.Image) error {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		return err
	}
	return s.storage.Upload(ctx, key, &buf, int64(buf.Len()), "image/jpeg")
}

func detectLyricsLanguage(provided, content string) string {
	if lang := strings.TrimSpace(provided); lang != "" {
		return lang
	}
	for _, r := range content {
		if (r >= 0x0600 && r <= 0x06FF) ||
			(r >= 0x0750 && r <= 0x077F) ||
			(r >= 0x08A0 && r <= 0x08FF) ||
			(r >= 0xFB50 && r <= 0xFDFF) ||
			(r >= 0xFE70 && r <= 0xFEFF) {
			return "fa"
		}
	}
	return "en"
}

func (s *Service) insertLyricsTx(ctx context.Context, tx *sqlx.Tx, trackID uuid.UUID, language, lyricsType, content string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO lyrics (track_id, language, type, content)
		VALUES ($1, $2, $3, $4)
	`, trackID, language, lyricsType, content)
	if err != nil {
		return err
	}
	return nil
}

func looksLikeLRC(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		return strings.HasPrefix(line, "[")
	}
	return false
}

// plainToApproximateLRC converts plain text lyrics to approximate LRC format
// by evenly distributing lines across the track duration.
func plainToApproximateLRC(plain string, durationSeconds int) string {
	lines := strings.Split(plain, "\n")
	if len(lines) == 0 {
		return ""
	}

	// Strip trailing empty lines
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}

	// Only count non-empty lines for timing, but keep all lines for structure
	lineCount := 0
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			lineCount++
		}
	}
	if lineCount == 0 {
		return ""
	}

	interval := float64(durationSeconds) / float64(lineCount)
	var b strings.Builder
	lineIdx := 0
	for _, line := range lines {
		text := strings.TrimSpace(line)
		if text == "" {
			b.WriteString("\n")
			continue
		}
		sec := float64(lineIdx) * interval
		min := int(sec) / 60
		s := int(sec) % 60
		cs := int((sec - float64(int(sec))) * 100)
		b.WriteString(fmt.Sprintf("[%02d:%02d.%02d]%s\n", min, s, cs, text))
		lineIdx++
	}
	return b.String()
}

func (s *Service) isExternalURL(rawURL string) bool {
	baseURL := s.getBaseURLPrefix(context.Background())
	if baseURL == "" {
		return strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://")
	}
	// Compare hosts so http:// and https:// on the same origin are both
	// treated as internal. Without host comparison, a same-origin http:// URL
	// was wrongly treated as external and needlessly re-hosted during
	// finalization.
	baseU, err := url.Parse(baseURL)
	if err != nil {
		return strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://")
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://")
	}
	return u.Host != baseU.Host
}

func (s *Service) rehostExternalImage(ctx context.Context, imageURL, draftID, entityType string) (string, error) {
	parsed, err := url.Parse(imageURL)
	if err != nil {
		return "", fmt.Errorf("parse url: %w", err)
	}

	ext := filepath.Ext(parsed.Path)
	if ext == "" {
		ext = ".jpg"
	}
	key := fmt.Sprintf("%s/%s-%s%s", CatalogExternImages, draftID, entityType, ext)

	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL, nil)
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download returned status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read body: %w", err)
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "image/jpeg"
	}

	if err := s.storage.Upload(ctx, key, bytes.NewReader(data), int64(len(data)), contentType); err != nil {
		return "", fmt.Errorf("store: %w", err)
	}

	if err := s.recordMedia(ctx, key, "", contentType, int64(len(data))); err != nil {
		s.logger.Warn("failed to record media in db", zap.Error(err))
	}

	return key, nil
}

func isNotFoundStorageErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, platformstorage.ErrNotFound) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "NoSuchKey") ||
		strings.Contains(msg, "NotFound") ||
		strings.Contains(msg, "status code: 404")
}

func (s *Service) recordMedia(ctx context.Context, objectKey, publicURL, mimeType string, fileSize int64) error {
	if platformstorage.IsPresignedURL(publicURL) {
		publicURL = ""
	}
	mediaType := "image"
	if strings.HasPrefix(mimeType, "audio/") {
		mediaType = "audio"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO media (media_type, storage_provider, object_key, public_url, mime_type, file_size, metadata)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT DO NOTHING
	`, mediaType, "minio", objectKey, strPtr(publicURL), mimeType, fileSize, `{"source": "ingestion-rehost"}`)
	return err
}
