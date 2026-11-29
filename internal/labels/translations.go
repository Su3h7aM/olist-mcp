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

// CodeScope identifies the field for an enum code without a documented label.
type CodeScope struct {
	Resource string
	Schema   string
	Field    string
}

var reviewedOverrides = sync.OnceValues(func() ([]Override, error) {
	return ParseOverrides(embeddedOverridesJSON)
})

// ReviewedCode returns the reviewed label for an undocumented code, if any.
func ReviewedCode(scope CodeScope, code string) (string, error) {
	overrides, err := reviewedOverrides()
	if err != nil {
		return "", err
	}
	for _, o := range overrides {
		if o.Field == scope.Field && o.Code == code &&
			((o.Schema != "" && o.Schema == scope.Schema) || (o.Resource != "" && o.Resource == scope.Resource)) {
			return o.Label, nil
		}
	}
	return "", nil
}

// ReviewCodeCoverage checks the reviewed slugs for codes without a documented label.
func ReviewCodeCoverage() ([]UnlabeledEnum, error) {
	overrides, err := reviewedOverrides()
	if err != nil {
		return nil, err
	}
	for _, o := range overrides {
		if !naming.Slug(o.Label) {
			return nil, fmt.Errorf("label override for %q code %q has invalid English slug %q", o.Field, o.Code, o.Label)
		}
		match := func(scope string, schema bool) bool {
			return slices.ContainsFunc(auditEntries, func(a AuditEntry) bool {
				name := a.Resource
				if schema {
					name = a.Schema
				}
				return name == scope && a.Field == o.Field && slices.Contains(a.UnlabeledCodes, o.Code)
			})
		}
		if (o.Resource != "" && !match(o.Resource, false)) || (o.Schema != "" && !match(o.Schema, true)) {
			return nil, fmt.Errorf("stale label override for resource %q schema %q field %q code %q", o.Resource, o.Schema, o.Field, o.Code)
		}
	}
	return computeUnlabeled(auditEntries, overrides), nil
}
