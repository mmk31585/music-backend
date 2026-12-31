package track

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseUniqueUUIDs(t *testing.T) {
	id1 := uuid.New()
	id2 := uuid.New()
	id3 := uuid.New()

	tests := []struct {
		name string
		raw  []string
		max  int
		want []uuid.UUID
	}{
		{
			name: "empty input",
			raw:  nil,
			max:  10,
			want: nil,
		},
		{
			name: "deduplicates and skips invalid",
			raw:  []string{id1.String(), "not-a-uuid", id1.String(), id2.String(), ""},
			max:  10,
			want: []uuid.UUID{id1, id2},
		},
		{
			name: "enforces max cap",
			raw:  []string{id1.String(), id2.String(), id3.String()},
			max:  2,
			want: []uuid.UUID{id1, id2},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseUniqueUUIDs(tc.raw, tc.max)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestSpreadByArtist(t *testing.T) {
	artistA := uuid.New()
	artistB := uuid.New()
	artistC := uuid.New()

	items := []Track{
		{ID: uuid.New(), ArtistID: artistA, Title: "A1"},
		{ID: uuid.New(), ArtistID: artistA, Title: "A2"},
		{ID: uuid.New(), ArtistID: artistA, Title: "A3"},
		{ID: uuid.New(), ArtistID: artistB, Title: "B1"},
		{ID: uuid.New(), ArtistID: artistB, Title: "B2"},
		{ID: uuid.New(), ArtistID: artistC, Title: "C1"},
	}

	got := spreadByArtist(items)
	require.Len(t, got, len(items))

	for i := 1; i < len(got); i++ {
		assert.NotEqual(t, got[i-1].ArtistID, got[i].ArtistID, "consecutive tracks at %d and %d shared artist", i-1, i)
	}

	seen := make(map[uuid.UUID]bool, len(got))
	for _, it := range got {
		seen[it.ID] = true
	}
	assert.Len(t, seen, len(items))
}

func TestSpreadByArtistSingleArtistPreservesAll(t *testing.T) {
	artistA := uuid.New()
	items := []Track{
		{ID: uuid.New(), ArtistID: artistA, Title: "A1"},
		{ID: uuid.New(), ArtistID: artistA, Title: "A2"},
		{ID: uuid.New(), ArtistID: artistA, Title: "A3"},
	}
	got := spreadByArtist(items)
	assert.Len(t, got, 3)
}
