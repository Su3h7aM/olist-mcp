package query

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog/naming"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

const maxArgumentChoices = 8

func invalidArgument(entity, path, hint string, choices []string) readRefusal {
	message := path + ". " + hint
	if len(entity) <= 64 && naming.Slug(entity) {
		message = "Entity " + entity + ", " + message
	}
	switch {
	case path != "entity" && len(choices) > maxArgumentChoices:
		message += " Call describe for the allowed values."
	case len(choices) != 0:
		message += " Allowed values are " + strings.Join(choices, ", ") + "."
	}
	return readRefusal{"invalid_arguments", message}
}

// UnavailableReadEntity gives the same public choices in read and describe.
func UnavailableReadEntity(entities []string) ReadError {
	return PublicReadError(unavailableReadEntity("", entities))
}

func unavailableReadEntity(name string, entities []string) readRefusal {
	hint := "Select an allowed entity."
	if len(entities) == 0 {
		hint = "No entities are available for this read."
	}
	return invalidArgument(name, "entity", hint, entities)
}

// Decode rejected input a second time for the JSON Pointer. Valid input keeps
// the same decoding rules, including exact integer values.
func rejectedArgumentPath(raw []byte) string {
	var input readInput
	err := json.Unmarshal(raw, &input, json.RejectUnknownMembers(true), json.MatchCaseInsensitiveNames(true))
	var pointer jsontext.Pointer
	var semantic *json.SemanticError
	var syntax *jsontext.SyntacticError
	switch {
	case errors.As(err, &semantic):
		pointer = semantic.JSONPointer
	case errors.As(err, &syntax):
		pointer = syntax.JSONPointer
	}
	var path strings.Builder
	for token := range pointer.Tokens() {
		switch {
		case digitsOnly(token) && path.Len() != 0:
			fmt.Fprintf(&path, "[%s]", token)
		case len(token) <= 64 && naming.Slug(token):
			if path.Len() != 0 {
				path.WriteByte('.')
			}
			path.WriteString(token)
		default:
			return "arguments"
		}
	}
	if path.Len() == 0 {
		return "arguments"
	}
	return path.String()
}

func argumentIndex(path string, index int) string {
	return fmt.Sprintf("%s[%d]", path, index)
}

func fieldChoices(entity entityDescriptor, allowed func(fieldDescriptor) bool) []string {
	var names []string
	for _, field := range entity.fields {
		if allowed(field) {
			names = append(names, field.name)
		}
	}
	return names
}

func anyField(fieldDescriptor) bool      { return true }
func filterField(f fieldDescriptor) bool { return f.indexKey != "" || f.rangeKey != "" }
func groupField(f fieldDescriptor) bool  { return f.documentPath == "" }
func sumField(f fieldDescriptor) bool    { return f.kind == decimal }

var predicateOperators = [...]string{"eq", "in", "gte", "lte"}

func filterOperators(field fieldDescriptor) []string {
	if field.rangeKey != "" {
		return predicateOperators[:]
	}
	return predicateOperators[:2]
}

func filterOperatorChoices(field fieldDescriptor) []string {
	return operatorNames(filterOperators(field))
}

func operatorNames(operators []string) []string {
	choices := make([]string, len(operators))
	for i, op := range operators {
		choices[i], _ = vocabulary.English(vocabulary.Filter, "", op)
	}
	return choices
}

func enumChoices(field fieldDescriptor) []string {
	choices := make([]string, 0, len(field.enumValues))
	for _, value := range field.enumValues {
		choices = append(choices, value.slug)
	}
	return choices
}

func filterValueHint(field fieldDescriptor) string {
	switch {
	case field.enumScope != "":
		return "Select an allowed value."
	case field.positiveID:
		return "Use a positive integer."
	}
	switch field.kind {
	case integer:
		return "Use an integer."
	case decimal:
		return "Use a decimal string."
	case boolType:
		return "Use true or false."
	case date:
		return "Use a date in YYYY-MM-DD format."
	case timestamp:
		return "Use an RFC 3339 timestamp."
	default:
		return "Use a valid string."
	}
}

func (p *planner) relationChoices(index int) []string {
	var names []string
	for _, edge := range p.model.relations {
		if edge.from == index && p.allowsModule(edge.module) {
			names = append(names, edge.name)
		}
	}
	return names
}

func (p *planner) allowsModule(module string) bool {
	return module == "" || !slices.ContainsFunc(p.grants, func(grant readGrant) bool {
		return !grant.ReadModules[module]
	})
}
