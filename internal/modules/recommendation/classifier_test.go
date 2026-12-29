package recommendation

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClassifyGenreFamilies(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		expected []string
	}{
		{name: "empty string", raw: "", expected: nil},
		{name: "whitespace only", raw: "   ", expected: nil},
		{name: "unknown genre", raw: "Jazz", expected: nil},
		{name: "hip hop", raw: "Hip Hop", expected: []string{"hip_hop_rap"}},
		{name: "hip-hop hyphenated", raw: "Hip-Hop", expected: []string{"hip_hop_rap"}},
		{name: "rap", raw: "Rap", expected: []string{"hip_hop_rap"}},
		{name: "pop rap compound", raw: "pop rap", expected: []string{"hip_hop_rap", "pop"}},
		{name: "hip hop and pop compound", raw: "Hip Hop & Pop", expected: []string{"hip_hop_rap", "pop"}},
		{name: "alternative and pop compound", raw: "Alternative & Pop", expected: []string{"pop", "alternative_indie"}},
		{name: "synth-pop", raw: "synth-pop", expected: []string{"pop"}},
		{name: "r&b", raw: "R&B", expected: []string{"rnb_soul"}},
		{name: "rnb", raw: "rnb", expected: []string{"rnb_soul"}},
		{name: "indie pop", raw: "Indie Pop", expected: []string{"pop", "alternative_indie"}},
		{name: "electronic", raw: "Electronic", expected: []string{"electronic"}},
		{name: "lo-fi", raw: "lo-fi", expected: []string{"electronic"}},
		{name: "rock", raw: "alt-rock", expected: []string{"rock"}},
		{name: "traditional persian", raw: "Persian Classical", expected: []string{"traditional_persian"}},
		{name: "persian hip hop with zwnj", raw: "هیپ\u200cهاپ", expected: []string{"hip_hop_rap"}},
		{name: "persian hip hop with space", raw: "هیپ هاپ", expected: []string{"hip_hop_rap"}},
		{name: "persian pop", raw: "پاپ", expected: []string{"pop"}},
		{name: "persian traditional", raw: "سنتی", expected: []string{"traditional_persian"}},
		{name: "persian fusion", raw: "تلفیقی", expected: []string{"traditional_persian"}},
		{name: "persian rnb", raw: "آر اند بی", expected: []string{"rnb_soul"}},
		{name: "persian rock", raw: "راک", expected: []string{"rock"}},
		{name: "persian electronic", raw: "الکترونیک", expected: []string{"electronic"}},
		{name: "persian alternative", raw: "آلترناتیو", expected: []string{"alternative_indie"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			actual := ClassifyGenreFamilies(tc.raw)
			if tc.expected == nil {
				assert.Empty(t, actual)
				return
			}
			assert.ElementsMatch(t, tc.expected, actual)
		})
	}
}

func TestExpandGenreSynonyms(t *testing.T) {
	t.Run("empty input", func(t *testing.T) {
		assert.Nil(t, ExpandGenreSynonyms(nil))
		assert.Nil(t, ExpandGenreSynonyms([]string{}))
	})

	t.Run("hip hop expands to synonyms and persian", func(t *testing.T) {
		expanded := ExpandGenreSynonyms([]string{"Hip Hop"})
		assert.Contains(t, expanded, "hip hop")
		assert.Contains(t, expanded, "hip-hop")
		assert.Contains(t, expanded, "rap")
		assert.Contains(t, expanded, "pop rap")
		assert.Contains(t, expanded, "هیپ\u200cهاپ")
		assert.Contains(t, expanded, "رپ")
	})

	t.Run("compound genre expands both families", func(t *testing.T) {
		expanded := ExpandGenreSynonyms([]string{"Hip Hop & Pop"})
		assert.Contains(t, expanded, "hip hop & pop")
		assert.Contains(t, expanded, "rap")
		assert.Contains(t, expanded, "synth-pop")
		assert.Contains(t, expanded, "پاپ")
	})

	t.Run("unknown genre still preserved lowercase", func(t *testing.T) {
		expanded := ExpandGenreSynonyms([]string{"Jazz"})
		assert.Equal(t, []string{"jazz"}, expanded)
	})
}

func TestDiversifyByArtist(t *testing.T) {
	a1 := "a1"
	a2 := "a2"
	a3 := "a3"

	items := []TrackItem{
		{ID: "t1", ArtistID: &a1},
		{ID: "t2", ArtistID: &a1},
		{ID: "t3", ArtistID: &a1},
		{ID: "t4", ArtistID: &a2},
		{ID: "t5", ArtistID: &a3},
	}

	t.Run("caps per artist then backfills to limit", func(t *testing.T) {
		res := DiversifyByArtist(items, 2, 5)
		assert.Len(t, res, 5)
		// First 4 must obey the maxPerArtist=2 cap: t1, t2, t4, t5; then t3 backfills slot 5.
		assert.Equal(t, []string{"t1", "t2", "t4", "t5", "t3"}, []string{res[0].ID, res[1].ID, res[2].ID, res[3].ID, res[4].ID})
	})

	t.Run("truncates to limit cleanly when enough diverse tracks exist", func(t *testing.T) {
		res := DiversifyByArtist(items, 1, 3)
		assert.Len(t, res, 3)
		assert.Equal(t, []string{"t1", "t4", "t5"}, []string{res[0].ID, res[1].ID, res[2].ID})
	})

	t.Run("zero limit returns empty", func(t *testing.T) {
		assert.Empty(t, DiversifyByArtist(items, 2, 0))
	})

	t.Run("nil artist IDs are never capped", func(t *testing.T) {
		noArtist := []TrackItem{
			{ID: "n1"},
			{ID: "n2"},
			{ID: "n3"},
		}
		res := DiversifyByArtist(noArtist, 1, 3)
		assert.Len(t, res, 3)
	})
}
