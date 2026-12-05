package replica

import (
	"encoding/json"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

// typedField maps a scalar to its JSON path in the list and detail responses.
// An empty list path uses the detail path. The flags limit a field to one response.
type typedField struct {
	column, cast, detailPath, listPath string
	fallbackPath                       string
	detailOnly, listOnly               bool
	// money marks a numeric field that carries money in the contract. Every
	// other numeric field is a quantity, a rate or a dimension, and the read
	// model publishes it as an exact decimal string.
	money bool
	// generated fields are calculated by PostgreSQL from the stored payload.
	generated      bool
	enum, listEnum string
	// lookup names the global code table that the column refers to.
	lookup string
	// Custom enum writers apply their own observation guards.
	customEnum bool
	enumSQL    func(string) string
	transform  func(string) string
	// A present list value can clear a key even if normalization returns NULL.
	clearWhenObserved bool
	// A list fills gaps in a description that a detail already supplied.
	preferDetail bool
	// anchor applies to a replaced collection: a record that omits the field
	// keeps the stored value while the anchor column of its position is unchanged.
	anchor string
}

// A catalog record can have a description on its own route and a name in a reference.
var descriptionWithEmbeddedName = typedField{column: "description", detailPath: "descricao", fallbackPath: "nome", preferDetail: true}

type typedProjection struct {
	columns, values, assignments, observedAssignments string
}

func projectFields(fields []typedField, detail bool, alias, payload string) typedProjection {
	var p typedProjection
	for _, field := range fields {
		if field.generated || field.customEnum || (detail && field.listOnly) {
			continue
		}
		path := field.detailPath
		if !detail {
			if field.detailOnly {
				continue
			}
			path = field.listPayloadPath()
		}
		key := "'{" + path + "}'"
		value := payloadValue(field, path)
		p.columns += "," + field.column
		p.values += "," + value
		p.assignments += "," + observedUpsert(alias, field.column, payload, key, field.fallbackPath)
		guard := " AND " + alias + ".revision <= $4"
		if field.listOnly {
			// The list revision guards fields that the detail cannot update.
			guard = ""
		}
		p.observedAssignments += "," + assignObserved(field.column, "r", key, value, alias, guard)
	}
	return p
}

// selectedAssignments keeps the stored value of a typed field when the incoming
// list page does not carry it, or when the row holds a newer observation.
// A page reads the value it selected, because PostgreSQL has no FROM in
// ON CONFLICT DO UPDATE.
func selectedAssignments(fields []typedField, alias string) string {
	var assignments string
	for _, field := range fields {
		if field.generated || field.customEnum {
			continue
		}
		if field.clearWhenObserved {
			guard := " AND " + alias + ".revision <= excluded.list_revision"
			if field.listOnly {
				guard = ""
			}
			assignments += "," + assignObserved(field.column, "excluded.list_item", "'{"+field.listPayloadPath()+"}'", "excluded."+field.column, alias, guard)
			continue
		}
		value := "excluded." + field.column
		condition := value + " IS NOT NULL AND " + alias + ".revision <= excluded.revision"
		if field.preferDetail {
			condition += " AND (NOT " + alias + ".detail_loaded OR " + alias + ".deleted_at IS NOT NULL OR " + alias + "." + field.column + " IS NULL)"
		}
		assignments += "," + assignIf(field.column, condition, value, alias)
	}
	return assignments
}

// updateAssignments sets the typed columns of a detail from the payload r of an
// UPDATE ... FROM (SELECT $n::jsonb r) statement. A value that the observation
// omits keeps the stored one.
func updateAssignments(fields []typedField, alias string) string {
	var assignments string
	for _, field := range fields {
		if field.generated {
			continue
		}
		assignments += "," + field.column + "=COALESCE(" + payloadValue(field, field.detailPath) + "," + alias + "." + field.column + ")"
	}
	return assignments
}

// projectInsert returns the columns and values of one embedded row for an
// insert. The statement names the row r, and an embedded row has no list form.
func projectInsert(fields []typedField) typedProjection {
	var p typedProjection
	for _, field := range fields {
		if field.generated || field.customEnum {
			continue
		}
		p.columns += "," + field.column
		p.values += "," + payloadValue(field, field.detailPath)
	}
	return p
}

// enumSlug makes the dictionary supply the SQL projection of an enum column, so
// the list and the detail write the same slugs. The column rejects the empty
// slug of an unknown upstream code.
func enumSlug(field typedField) typedField {
	return enumSlugWithUnknown(field, func(string) string { return "''" })
}

// enumSlugNullable keeps an undocumented upstream code in raw without writing
// an empty slug that would fail the column check.
func enumSlugNullable(field typedField) typedField {
	return enumSlugWithUnknown(field, func(string) string { return "NULL" })
}

func enumSlugWithUnknown(field typedField, unknown func(value string) string) typedField {
	scope := field.enum
	codes := make(map[string]string)
	for _, item := range scopeEnums(scope) {
		codes[item.olist] = item.slug
	}
	body, _ := json.Marshal(codes)
	lookup := "'" + strings.ReplaceAll(string(body), "'", "''") + "'::jsonb"
	field.enumSQL = func(value string) string {
		return "CASE WHEN " + value + " IS NOT NULL THEN COALESCE(" + lookup + "->>(" + value + ")," + unknown(value) + ") END"
	}
	return field
}

// scopeEnum is one reviewed member of a contract enum.
type scopeEnum struct{ olist, slug, label string }

// scopeEnums returns the members of a contract scope. It panics on a scope or a
// member that the vocabulary does not name, because the registry is static.
func scopeEnums(scope string) []scopeEnum {
	var members []scopeEnum
	for _, item := range vocabulary.Inventory() {
		if item.Kind != vocabulary.Enum || item.Scope != scope {
			continue
		}
		slug, ok := vocabulary.English(item.Kind, scope, item.Olist)
		if !ok {
			panic("unmapped enum: " + item.Key.String())
		}
		members = append(members, scopeEnum{item.Olist, slug, item.Label})
	}
	if len(members) == 0 {
		panic("unknown enum scope: " + scope)
	}
	return members
}

// payloadValue reads one scalar of the payload r and casts it to its column type.
func payloadValue(field typedField, path string) string {
	value := "r#>>'{" + path + "}'"
	if field.fallbackPath != "" {
		value = "COALESCE(" + value + ",r#>>'{" + field.fallbackPath + "}')"
	}
	switch field.cast {
	case "":
	case "date":
		// to_date also reads a competence month (YYYY-MM) as its first day.
		value = "to_date(" + olistTemporal(value) + ",'YYYY-MM-DD')"
	case "timestamp", "timestamptz":
		value = olistTemporal(value) + "::" + field.cast
	case "numeric":
		value = olistNumeric(value) + "::numeric"
	default:
		value = "NULLIF(" + value + ",'')::" + field.cast
	}
	if field.enumSQL != nil {
		return field.enumSQL(value)
	}
	if field.transform != nil {
		return field.transform(value)
	}
	return value
}

const (
	// Decimal-comma text can have grouping dots and a percent suffix.
	olistNumericRule        = "'^-?[0-9.]*,[0-9]+%?$'"
	olistNumericPercentRule = "'^[+-]?[0-9]+([.][0-9]+)?%$'"
	// olistTemporalRule matches the zero date (0000-00-00, 0000-00) that Olist
	// writes when a date is not set; PostgreSQL has no year 0.
	olistTemporalRule = "'^0000-00.*$'"
)

// olistTemporal is NULL for an empty date and for the zero date that Olist
// writes when a date is not set.
func olistTemporal(value string) string {
	return "NULLIF(regexp_replace(" + value + "," + olistTemporalRule + ",''),'')"
}

// olistNumeric keeps the number on the percentage scale when Olist adds a % suffix.
func olistNumeric(value string) string {
	return "(CASE WHEN " + value + " ~ " + olistNumericRule + " THEN translate(" + value + ",',.%','.')" +
		" WHEN " + value + " ~ " + olistNumericPercentRule + " THEN left(" + value + ",-1)" +
		" ELSE NULLIF(" + value + ",'') END)"
}

func (field typedField) listPayloadPath() string {
	if field.listPath != "" {
		return field.listPath
	}
	return field.detailPath
}

func orderCalendarDate(value string) string { return "replica.order_date(" + value + ")" }
func skuKey(value string) string            { return "replica.sku_key(" + value + ")" }

func (r Resource) typedProjection(detail bool, alias, payload string) typedProjection {
	for _, spec := range registry {
		if spec.Name == r.Name {
			return projectFields(spec.typedFields, detail, alias, payload)
		}
	}
	return typedProjection{}
}

// referenceAssignment keeps a foreign key when the observation omits its field.
func referenceAssignment(alias, column, payload string, path ...string) string {
	return observedUpsert(alias, column, payload, "'{"+strings.Join(path, ",")+"}'", "")
}

func observedUpsert(alias, column, payload, path, fallbackPath string) string {
	guard := ""
	if payload == "list_item" {
		guard = " AND " + alias + ".revision <= excluded.list_revision"
	}
	source := "excluded." + payload
	present := source + "#>" + path + " IS NOT NULL"
	if fallbackPath != "" {
		present = "(" + present + " OR " + source + "#>'{" + fallbackPath + "}' IS NOT NULL)"
	}
	return assignIf(column, present+guard, "excluded."+column, alias)
}

func assignObserved(column, source, path, value, alias, guard string) string {
	return assignIf(column, source+"#>"+path+" IS NOT NULL"+guard, value, alias)
}

func assignIf(column, condition, value, alias string) string {
	return column + "=CASE WHEN " + condition + " THEN " + value + " ELSE " + alias + "." + column + " END"
}
