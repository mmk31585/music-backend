package common

import "testing"

func TestNormalizeCanonicalGenre(t *testing.T) {
	cases := []struct {
		raw      string
		wantName string
		wantSlug string
		wantOK   bool
	}{
		{"SolAhangs.Com", "", "", false},
		{"Music", "", "", false},
		{"music", "", "", false},
		{"https://radiojavan.com", "", "", false},
		{"Hip-hop & Rap", "Hip-Hop & Rap", "hip-hop", true},
		{"Rap/Hip Hop", "Hip-Hop & Rap", "hip-hop", true},
		{"pop rap", "Hip-Hop & Rap", "hip-hop", true},
		{"Pop & International Pop", "Pop", "pop", true},
		{"synth-pop", "Pop", "pop", true},
		{"Electro", "Electronic", "electronic", true},
		{"Alternative & Indie Pop & Folk", "Alternative & Indie", "indie", true},
		{"Traditional", "Traditional", "traditional", true},
		{"سنتی", "Traditional", "traditional", true},
	}

	for _, tc := range cases {
		got, ok := NormalizeCanonicalGenre(tc.raw)
		if ok != tc.wantOK {
			t.Errorf("NormalizeCanonicalGenre(%q) ok = %v, want %v", tc.raw, ok, tc.wantOK)
			continue
		}
		if ok && (got.Name != tc.wantName || got.Slug != tc.wantSlug) {
			t.Errorf("NormalizeCanonicalGenre(%q) = (%q, %q), want (%q, %q)", tc.raw, got.Name, got.Slug, tc.wantName, tc.wantSlug)
		}
	}
}
