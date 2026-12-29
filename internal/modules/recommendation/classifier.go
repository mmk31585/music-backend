package recommendation

import (
	"sort"
	"strings"
)

// genreFamilyDef defines a canonical genre family and its English & Persian aliases.
type genreFamilyDef struct {
	Family  string
	Aliases []string
}

var genreFamilies = []genreFamilyDef{
	{
		Family: "hip_hop_rap",
		Aliases: []string{
			"hip hop", "hip-hop", "hiphop", "rap", "pop rap", "trap", "drill",
			"هیپ هاپ", "هیپ\u200cهاپ", "رپ",
		},
	},
	{
		Family: "rnb_soul",
		Aliases: []string{
			"r&b", "rnb", "r & b", "soul", "neo-soul", "rhythm and blues",
			"آر اند بی",
		},
	},
	{
		Family: "pop",
		Aliases: []string{
			"pop", "synth-pop", "dance pop", "indie pop", "persian pop",
			"پاپ",
		},
	},
	{
		Family: "alternative_indie",
		Aliases: []string{
			"alternative", "indie", "alt-pop", "alternative & pop",
			"آلترناتیو",
		},
	},
	{
		Family: "electronic",
		Aliases: []string{
			"electronic", "edm", "house", "techno", "synthwave", "ambient", "lo-fi",
			"الکترونیک",
		},
	},
	{
		Family: "rock",
		Aliases: []string{
			"rock", "alt-rock", "post-rock", "metal",
			"راک",
		},
	},
	{
		Family: "traditional_persian",
		Aliases: []string{
			"traditional", "persian classical", "folk",
			"سنتی", "تلفیقی", "فولک",
		},
	},
}

// normalizeGenreText lowercases, trims, normalizes Arabic letters to Persian,
// and collapses ZWNJ/punctuation spacing for reliable alias matching.
func normalizeGenreText(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	replacer := strings.NewReplacer(
		"\u200c", " ", // ZWNJ -> space
		"ي", "ی",
		"ك", "ک",
		"ة", "ه",
		"/", " & ",
		",", " & ",
		";", " & ",
	)
	s = replacer.Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

// matchesAlias checks whether normalized genre text matches a normalized alias
// either directly, as a compound part split on "&", or as a whole-word substring
// (to avoid false positives like "rap" inside "therapy" or "pop" inside "lollipop").
func matchesAlias(normText, normAlias string) bool {
	if normText == normAlias {
		return true
	}

	// Check compound segments separated by "&"
	parts := strings.Split(normText, "&")
	for _, part := range parts {
		p := strings.TrimSpace(part)
		if p == normAlias {
			return true
		}
	}

	// For multi-word or hyphenated aliases, check substring containment.
	if strings.ContainsAny(normAlias, " -&") {
		if strings.Contains(normText, normAlias) {
			return true
		}
	}

	// Check token-level match (split on space, hyphen, &)
	tokens := strings.FieldsFunc(normText, func(r rune) bool {
		return r == ' ' || r == '-' || r == '&' || r == '_'
	})
	for _, tok := range tokens {
		if tok == normAlias {
			return true
		}
	}

	return false
}

// ClassifyGenreFamilies maps a raw English or Persian genre label (including
// compound tags like "Hip Hop & Pop" or "Alternative & Pop") into canonical
// multi-family cluster identifiers.
func ClassifyGenreFamilies(raw string) []string {
	norm := normalizeGenreText(raw)
	if norm == "" {
		return nil
	}

	var matched []string
	seen := make(map[string]struct{}, 2)

	for _, def := range genreFamilies {
		for _, alias := range def.Aliases {
			normAlias := normalizeGenreText(alias)
			if matchesAlias(norm, normAlias) {
				if _, ok := seen[def.Family]; !ok {
					seen[def.Family] = struct{}{}
					matched = append(matched, def.Family)
				}
				break
			}
		}
	}

	return matched
}

// ExpandGenreSynonyms expands a list of raw genre names into a deduplicated,
// lowercase slice containing the original labels plus all aliases belonging to
// every matching canonical genre family.
func ExpandGenreSynonyms(genres []string) []string {
	if len(genres) == 0 {
		return nil
	}

	seen := make(map[string]struct{})
	add := func(s string) {
		trimmed := strings.ToLower(strings.TrimSpace(s))
		if trimmed == "" {
			return
		}
		seen[trimmed] = struct{}{}
	}

	familiesToExpand := make(map[string]struct{})
	for _, g := range genres {
		trimmed := strings.TrimSpace(g)
		if trimmed == "" {
			continue
		}
		add(trimmed)
		for _, fam := range ClassifyGenreFamilies(trimmed) {
			familiesToExpand[fam] = struct{}{}
		}
	}

	for _, def := range genreFamilies {
		if _, ok := familiesToExpand[def.Family]; !ok {
			continue
		}
		for _, alias := range def.Aliases {
			add(alias)
		}
	}

	if len(seen) == 0 {
		return nil
	}

	result := make([]string, 0, len(seen))
	for k := range seen {
		result = append(result, k)
	}
	sort.Strings(result)
	return result
}

// DiversifyByArtist caps up to maxPerArtist tracks per artist in the primary
// pass and backfills deferred tracks only if needed to reach limit.
func DiversifyByArtist(items []TrackItem, maxPerArtist int, limit int) []TrackItem {
	if limit <= 0 || len(items) == 0 {
		return []TrackItem{}
	}

	if maxPerArtist <= 0 {
		if len(items) > limit {
			return append([]TrackItem(nil), items[:limit]...)
		}
		return append([]TrackItem(nil), items...)
	}

	artistCounts := make(map[string]int)
	result := make([]TrackItem, 0, limit)
	var overflow []TrackItem

	for _, item := range items {
		if item.ArtistID != nil && *item.ArtistID != "" {
			if artistCounts[*item.ArtistID] >= maxPerArtist {
				overflow = append(overflow, item)
				continue
			}
			artistCounts[*item.ArtistID]++
		}
		result = append(result, item)
		if len(result) >= limit {
			break
		}
	}

	for _, item := range overflow {
		if len(result) >= limit {
			break
		}
		result = append(result, item)
	}

	return result
}
