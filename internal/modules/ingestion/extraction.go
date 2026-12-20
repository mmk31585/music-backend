package ingestion

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mmk31585/music-backend/internal/pkg/audioinfo"

	"github.com/dhowden/tag"
)

type extractionResult struct {
	Tags     *ExtractedTags
	Artists  []string
	CoverArt []byte
	CoverExt string
	Audio    *audioinfo.Info
}

var (
	// Unwrap parenthetical/bracketed collaboration clauses like "(feat. X)" or "[با همراهی X]".
	collabParensRe = regexp.MustCompile(`(?i)[\(\[]\s*(?:(?:feat\.|ft\.)\s*|(?:featuring|feat|ft|با\s+همراهی|همراه\s+با|با\s+حضور|فیت)(?::\s*|\s+))([^\)\]]+?)\s*[\)\]]`)
	// Delimiters separating multiple artists (English and Persian).
	artistDelimiterRe = regexp.MustCompile(`(?i)(?:[,،;&/+]+|\s+(?:feat\.|ft\.)\s*|\s+(?:featuring|feat|ft)(?::\s*|\s+)|\s+(?:and|x)\s+|\s+(?:با\s+همراهی|همراه\s+با|با\s+حضور|فیت)(?::\s*|\s+)|\s+و\s+)`)
	// Leading collaboration marker left after splitting on punctuation (e.g. "A, feat. B").
	leadingCollabRe = regexp.MustCompile(`(?i)^(?:(?:feat\.|ft\.)\s*|(?:featuring|feat|ft|با\s+همراهی|همراه\s+با|با\s+حضور|فیت)(?::\s*|\s+))`)
)

// SplitArtistNames splits a raw artist credit string into individual artist names,
// handling English and Persian collaboration markers and separators while preserving order
// and deduplicating case-insensitively.
func SplitArtistNames(raw string) []string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}

	s = collabParensRe.ReplaceAllString(s, ", $1, ")
	parts := artistDelimiterRe.Split(s, -1)

	seen := make(map[string]bool, len(parts))
	artists := make([]string, 0, len(parts))
	for _, part := range parts {
		name := strings.TrimSpace(part)
		name = leadingCollabRe.ReplaceAllString(name, "")
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		artists = append(artists, name)
	}

	if len(artists) == 0 {
		return nil
	}
	return artists
}

func extractMetadata(fileName string, reader io.ReadSeeker) (*extractionResult, error) {
	ext := strings.ToLower(filepath.Ext(fileName))
	format := formatFromExt(ext)
	if format == "" {
		return nil, fmt.Errorf("%w: %s", ErrInvalidFileType, ext)
	}

	result := &extractionResult{}
	result.Tags = &ExtractedTags{}

	m, err := tag.ReadFrom(reader)
	if err == nil && m != nil {
		fillTags(m, result.Tags)

		if pic := m.Picture(); pic != nil {
			result.CoverArt = pic.Data
			result.CoverExt = extractExtFromMIME(pic.MIMEType)
			result.Tags.HasCoverArt = true
		}

		if _, err := reader.Seek(0, io.SeekStart); err == nil {
			audioInfo, err := audioinfo.Extract(reader)
			if err == nil && audioInfo != nil {
				result.Audio = audioInfo
				result.Tags.Duration = audioInfo.Duration
				result.Tags.Bitrate = audioInfo.Bitrate
				result.Tags.Format = audioInfo.Format
			}
		}
	} else {
		if _, err := reader.Seek(0, io.SeekStart); err == nil {
			audioInfo, err := audioinfo.Extract(reader)
			if err == nil && audioInfo != nil {
				result.Audio = audioInfo
				result.Tags.Duration = audioInfo.Duration
				result.Tags.Bitrate = audioInfo.Bitrate
				result.Tags.Format = audioInfo.Format
			}
		}
	}

	if result.Tags.Artist != "" {
		result.Artists = SplitArtistNames(result.Tags.Artist)
	}

	if result.Tags.Format == "" {
		result.Tags.Format = format
	}

	return result, nil
}

func fillTags(m tag.Metadata, t *ExtractedTags) {
	if v := m.Title(); v != "" {
		t.Title = v
	}
	if v := m.Artist(); v != "" {
		t.Artist = v
		t.Artists = SplitArtistNames(v)
	}
	if v := m.Album(); v != "" {
		t.Album = v
	}
	if v := m.AlbumArtist(); v != "" {
		t.AlbumArtist = v
	}
	if track, total := m.Track(); track > 0 {
		t.TrackNumber = track
		t.TrackTotal = total
	}
	if disc, total := m.Disc(); disc > 0 {
		t.DiscNumber = disc
		t.DiscTotal = total
	}
	if v := m.Year(); v > 0 {
		t.Year = v
	}
	if v := m.Genre(); v != "" {
		if genres := SplitGenreNames(v); len(genres) > 0 {
			t.Genre = strings.Join(genres, ", ")
		} else {
			t.Genre = v
		}
	}
	if v := m.Comment(); v != "" {
		t.Comment = v
	}
	if v := m.Composer(); v != "" {
		t.Composer = v
	}
	if v := m.Lyrics(); v != "" {
		t.Lyrics = v
	}
}

func formatFromExt(ext string) string {
	switch ext {
	case ".mp3":
		return "mp3"
	case ".flac":
		return "flac"
	case ".ogg":
		return "ogg"
	case ".m4a", ".aac":
		return "aac"
	case ".wav":
		return "wav"
	default:
		return ""
	}
}

func extractExtFromMIME(mime string) string {
	switch mime {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return ".jpg"
	}
}

func extractedTagsToJSON(t *ExtractedTags) (string, error) {
	sanitizeExtractedTags(t)
	data, err := json.Marshal(t)
	if err != nil {
		return "", fmt.Errorf("failed to marshal extracted tags: %w", err)
	}
	return string(data), nil
}

func sanitizeExtractedTags(t *ExtractedTags) {
	t.Title = sanitizeString(t.Title)
	t.Artist = sanitizeString(t.Artist)
	t.Album = sanitizeString(t.Album)
	t.AlbumArtist = sanitizeString(t.AlbumArtist)
	t.Genre = sanitizeString(t.Genre)
	t.Comment = sanitizeString(t.Comment)
	t.Composer = sanitizeString(t.Composer)
	t.Lyrics = sanitizeString(t.Lyrics)
}

func sanitizeString(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.Map(func(r rune) rune {
		if r == 0 {
			return -1
		}
		return r
	}, s)
}

func extractFirstLines(s string, maxLines int) string {
	if s == "" {
		return ""
	}
	lines := strings.SplitN(s, "\n", maxLines+1)
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	return strings.Join(lines, "\n")
}

func asJSONPointer(v interface{}) string {
	if v == nil {
		return "null"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func parseExtractedTags(rawJSON string) *ExtractedTags {
	var tags ExtractedTags
	if err := json.Unmarshal([]byte(rawJSON), &tags); err != nil {
		return &ExtractedTags{}
	}
	return &tags
}

var (
	id3v1GenrePrefixRe = regexp.MustCompile(`^\(\d{1,3}\)\s*`)
	genreSplitRe       = regexp.MustCompile(`[,،;/\\|•]+`)
)

// SplitGenreNames splits a raw genre tag (e.g. "Rap/Hip Hop", "Pop, Rock",
// "پاپ، سنتی / تلفیقی") into clean, deduplicated genre names while preserving
// compound names like "R&B" and "Drum & Bass".
func SplitGenreNames(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}

	raw = id3v1GenrePrefixRe.ReplaceAllString(raw, "")
	parts := genreSplitRe.Split(raw, -1)
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))

	for _, part := range parts {
		name := normalizeGenreName(part)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
	}
	return out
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
