package labels

import (
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Su3h7aM/olist-mcp/internal/catalog/naming"
)

//go:embed translations.tsv
var embeddedTranslations string

var reviewedTranslations = sync.OnceValues(func() (map[string]string, error) {
	return parseTranslations(embeddedTranslations)
})

func parseTranslations(data string) (map[string]string, error) {
	translations := make(map[string]string)
	for i, line := range strings.Split(data, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		quoted, slug, _ := strings.Cut(line, "\t")
		label, err := strconv.Unquote(quoted)
		if err != nil || label == "" || (slug != "-" && !naming.Slug(slug)) {
			return nil, fmt.Errorf("label translations line %d: expected a quoted label and a tab followed by a slug or '-'", i+1)
		}
		if _, exists := translations[label]; exists {
			return nil, fmt.Errorf("label translations line %d: duplicate label %q", i+1, label)
		}
		translations[label] = slug
	}
	return translations, nil
}

// ReviewedLabel returns the English slug for a documented OpenAPI label.
func ReviewedLabel(label string) (string, bool) {
	translations, err := reviewedTranslations()
	if err != nil {
		return "", false
	}
	slug := translations[label]
	if slug == "-" {
		return "", false
	}
	return slug, slug != ""
}

// ReviewCoverage lists documented labels that still need a reviewed name.
func ReviewCoverage() ([]string, error) {
	translations, err := reviewedTranslations()
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, label := range documentedLabels {
		if slug := translations[label]; slug == "" || slug == "-" {
			missing = append(missing, label)
		}
	}
	for _, label := range slices.Sorted(maps.Keys(translations)) {
		if !slices.Contains(documentedLabels, label) {
			return nil, fmt.Errorf("stale label translation %q", label)
		}
	}
	return missing, nil
}
