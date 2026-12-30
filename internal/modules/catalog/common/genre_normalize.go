package common

import (
	"strings"
)

// CanonicalGenre represents one curated, bilingual music genre.
type CanonicalGenre struct {
	Name         string
	NameFa       string
	Slug         string
	IsOnboarding bool
}

// CanonicalGenres is the authoritative set of 12 clean genres used across
// ingestion, catalog, and mobile/web onboarding.
var CanonicalGenres = []CanonicalGenre{
	{Name: "Pop", NameFa: "پاپ", Slug: "pop", IsOnboarding: true},
	{Name: "Hip-Hop & Rap", NameFa: "رپ و هیپ\u200cهاپ", Slug: "hip-hop", IsOnboarding: true},
	{Name: "Traditional", NameFa: "سنتی و اصیل", Slug: "traditional", IsOnboarding: true},
	{Name: "Rock", NameFa: "راک", Slug: "rock", IsOnboarding: true},
	{Name: "Alternative & Indie", NameFa: "آلترناتیو و ایندی", Slug: "indie", IsOnboarding: true},
	{Name: "Electronic", NameFa: "الکترونیک", Slug: "electronic", IsOnboarding: true},
	{Name: "R&B & Soul", NameFa: "آر اند بی و سول", Slug: "rnb", IsOnboarding: true},
	{Name: "Instrumental", NameFa: "بی\u200cکلام", Slug: "instrumental", IsOnboarding: true},
	{Name: "Lo-Fi & Chill", NameFa: "لو-فای و آرام", Slug: "lofi", IsOnboarding: true},
	{Name: "Folk & Fusion", NameFa: "محلی و تلفیقی", Slug: "folk", IsOnboarding: true},
	{Name: "Jazz & Blues", NameFa: "جاز و بلوز", Slug: "jazz", IsOnboarding: true},
	{Name: "Latin & Reggae", NameFa: "لاتین و رگی", Slug: "latin", IsOnboarding: true},
}

var junkGenreTokens = []string{
	".com", ".ir", ".net", ".org", ".co", "http://", "https://", "www.",
	"solahang", "radiojavan", "ganja2music", "musicfa", "nex1music",
}

var junkGenreExact = map[string]bool{
	"music":   true,
	"audio":   true,
	"song":    true,
	"songs":   true,
	"track":   true,
	"tracks":  true,
	"mp3":     true,
	"unknown": true,
	"other":   true,
	"misc":    true,
	"general": true,
	"none":    true,
	"n/a":     true,
}

// IsJunkGenre reports whether a raw ID3/metadata genre string is spam or meaningless.
func IsJunkGenre(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || len([]rune(s)) < 2 || len([]rune(s)) > 100 {
		return true
	}
	if junkGenreExact[s] {
		return true
	}
	for _, tok := range junkGenreTokens {
		if strings.Contains(s, tok) {
			return true
		}
	}
	return false
}

// NormalizeCanonicalGenre maps raw English/Persian/compound metadata tags into
// one of the 12 canonical genres. Returns (CanonicalGenre{}, false) for junk tags.
// When a valid custom tag doesn't match a known family, it returns the trimmed
// non-junk value with IsOnboarding=false so catalog data isn't silently lost.
func NormalizeCanonicalGenre(raw string) (CanonicalGenre, bool) {
	trimmed := strings.TrimSpace(raw)
	if IsJunkGenre(trimmed) {
		return CanonicalGenre{}, false
	}

	s := strings.ToLower(trimmed)
	s = strings.NewReplacer("-", " ", "_", " ", "/", " ", "&", " ").Replace(s)
	s = strings.Join(strings.Fields(s), " ")

	has := func(sub string) bool { return strings.Contains(s, sub) }

	switch {
	case has("hip hop") || has("hiphop") || has("rap") || has("trap") || has("drill") || has("رپ") || has("هیپ هاپ"):
		return CanonicalGenres[1], true // Hip-Hop & Rap
	case has("traditional") || has("sonati") || has("persian classic") || has("سنتی") || has("اصیل"):
		return CanonicalGenres[2], true // Traditional
	case has("lo fi") || has("lofi") || has("ambient") || has("chill") || has("لوفای") || has("آرام"):
		return CanonicalGenres[8], true // Lo-Fi & Chill
	case has("instrumental") || has("classical") || has("new age") || has("orchestral") || has("piano") || has("بی کلام") || has("بیکلام") || has("کلاسیک"):
		return CanonicalGenres[7], true // Instrumental
	case has("r b") || has("rnb") || has("rhythm and blues") || has("soul") || has("funk") || has("سول") || has("فانک"):
		return CanonicalGenres[6], true // R&B & Soul
	case has("alternative") || has("indie") || has("آلترناتیو") || has("ایندی"):
		return CanonicalGenres[4], true // Alternative & Indie
	case has("rock") || has("metal") || has("punk") || has("grunge") || has("راک") || has("متال"):
		return CanonicalGenres[3], true // Rock
	case has("synth pop") || has("synthpop"):
		return CanonicalGenres[0], true // Pop
	case has("electronic") || has("electro") || has("edm") || has("house") || has("techno") || has("trance") || has("dance") || has("synth") || has("الکترونیک") || has("دنس"):
		return CanonicalGenres[5], true // Electronic
	case has("folk") || has("fusion") || has("talfighi") || has("mahali") || has("محلی") || has("تلفیقی"):
		return CanonicalGenres[9], true // Folk & Fusion
	case has("jazz") || has("blues") || has("جاز") || has("بلوز"):
		return CanonicalGenres[10], true // Jazz & Blues
	case has("latin") || has("reggae") || has("country") || has("afro") || has("لاتین") || has("رگی"):
		return CanonicalGenres[11], true // Latin & Reggae
	case has("pop") || has("پاپ"):
		return CanonicalGenres[0], true // Pop
	default:
		slug := Slugify(trimmed)
		if slug == "" || len(slug) > 120 {
			return CanonicalGenre{}, false
		}
		return CanonicalGenre{
			Name:         trimmed,
			Slug:         slug,
			IsOnboarding: false,
		}, true
	}
}
