package catalog

import (
	"encoding/json"
	"testing"

	"github.com/mmk31585/music-backend/internal/modules/ingestion/enrichment"
	"github.com/stretchr/testify/assert"
)

func TestEnrichHelpers_DetectLyricsLanguage(t *testing.T) {
	assert.Equal(t, "fa", detectLyricsLanguage("شب انتظار", "Shajarian"))
	assert.Equal(t, "en", detectLyricsLanguage("Midnight", "Muse"))
	assert.Equal(t, "en", detectLyricsLanguage(""))
}

func TestEnrichHelpers_SuggestionPickers(t *testing.T) {
	suggestions := []enrichment.EnrichedSuggestion{
		{Field: "cover_url", Value: "https://cdn.example.com/1.jpg"},
		{Field: "genre", Value: "Pop"},
		{Field: "genre", Value: "pop"},
		{Field: "genre", Value: "Rock"},
		{Field: "genre", Value: "Jazz"},
		{Field: "duration", Value: float64(215.7)},
	}

	assert.Equal(t, "https://cdn.example.com/1.jpg", pickSuggestionString(suggestions, "album_cover_url", "cover_url"))
	assert.Equal(t, "", pickSuggestionString(suggestions, "missing"))

	genres := collectSuggestionStrings(suggestions, "genre", 2)
	assert.Equal(t, []string{"Pop", "Rock"}, genres)

	assert.Equal(t, 216, pickDurationSuggestion(&enrichment.EnrichmentResult{Suggestions: suggestions}))
	assert.Equal(t, 180, pickDurationSuggestion(&enrichment.EnrichmentResult{
		Suggestions: []enrichment.EnrichedSuggestion{{Field: "duration", Value: 180}},
	}))
	assert.Equal(t, 200, pickDurationSuggestion(&enrichment.EnrichmentResult{
		LRCLib: &enrichment.LRCLibResult{Duration: json.Number("199.6")},
	}))
	assert.Equal(t, 0, pickDurationSuggestion(nil))
}

func TestEnrichHelpers_ResolveCatalogStorageKey(t *testing.T) {
	assert.Equal(t, "catalog-audio/a.mp3", resolveCatalogStorageKey("https://cdn.example.com/bucket/catalog-audio/a.mp3"))
	assert.Equal(t, "ingestion-audio/b.mp3", resolveCatalogStorageKey("/ingestion-audio/b.mp3"))
	assert.Equal(t, "track.mp3", resolveCatalogStorageKey("uploads/track.mp3"))
	assert.Equal(t, "", resolveCatalogStorageKey("catalog-audio/../secret"))
	assert.Equal(t, "plain/file.mp3", resolveCatalogStorageKey("plain/file.mp3"))
}

func TestEnrichHelpers_DerefStr(t *testing.T) {
	assert.Equal(t, "", derefStr(nil))
	s := "hello"
	assert.Equal(t, "hello", derefStr(&s))
}
