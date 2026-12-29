package media

import (
	"regexp"
	"strings"
)

func sanitizeCategory(category string) string {
	category = strings.ToLower(strings.TrimSpace(category))

	re := regexp.MustCompile(`[^a-z0-9\-_]+`)
	category = re.ReplaceAllString(category, "-")

	category = strings.Trim(category, "-_")

	return category
}
