package replica

import (
	"slices"
	"strings"
)

// typedField maps a scalar to its JSON path in the list and detail responses.
// An empty list path uses the detail path. The flags limit a field to one response.
type typedField struct {
	column, cast, detailPath, listPath string
	fallbackPath                       string
	detailOnly, listOnly               bool
	// generated fields are calculated by PostgreSQL from the stored payload.
	generated      bool
	enum, listEnum string
	// lookup names the global code table that the column refers to.
	lookup string
	// custom fields have their own observation guards, so no projection writes them.
	custom    customRule
	transform func(string) string
	// A present list value can clear a key even if normalization returns NULL.
	clearWhenObserved bool
	// A list fills gaps in a description that a detail already supplied.
	preferDetail bool
	// anchor applies to a replaced collection: a record that omits the field
	// keeps the stored value while the anchor column of its position is unchanged.
	anchor string
}

// customRule says who writes a column that no projection writes.
type customRule int

const (
	projected customRule = iota
	// customHook is written by a hook of its table.
	customHook
	// customAlways takes the value of each observation that holds the row.
	customAlways
	// customPresent takes the value when the observation carries the key.
	customPresent
)

// typed declares one column for each word, "column" or "column:path", where path
// is a comma-separated key chain. A word without a path names the column itself.
func typed(cast, words string) []typedField {
	var fields []typedField
	for _, word := range strings.Fields(words) {
		column, path, found := strings.Cut(word, ":")
		if !found {
			path = column
		}
		fields = append(fields, typedField{column: column, cast: cast, detailPath: path})
	}
	return fields
}

func text(words string) []typedField     { return typed("", words) }
func numeric(words string) []typedField  { return typed("numeric", words) }
func integers(words string) []typedField { return typed("bigint", words) }
func dates(words string) []typedField    { return typed("date", words) }
func booleans(words string) []typedField { return typed("boolean", words) }
func objects(words string) []typedField  { return typed("jsonb", words) }

// timestamps are Olist date-times that can carry their own offset.
func timestamps(words string) []typedField {
	fields := typed("", words)
	for i := range fields {
		fields[i].transform = olistTimestamp
	}
	return fields
}

func columns(groups ...[]typedField) []typedField { return slices.Concat(groups...) }

func one(field typedField) []typedField { return []typedField{field} }

// cast64 stores a code as a number.
func (field typedField) cast64() typedField {
	field.cast = "bigint"
	return field
}

// onList limits a field to the list response.
func (field typedField) onList() typedField {
	field.listOnly = true
	return field
}

func (field typedField) written(rule customRule) typedField {
	field.custom = rule
	return field
}

// detailOnly limits fields to the detail response.
func detailOnly(groups ...[]typedField) []typedField {
	fields := columns(groups...)
	for i := range fields {
		fields[i].detailOnly = true
	}
	return fields
}

// schemaEnum names the contract enum of a property of a response schema.
func schemaEnum(schema, property string) string {
	return schemaProperties + schema + "/properties/" + property
}

// A catalog record can have a description on its own route and a name in a reference.
var descriptionWithEmbeddedName = typedField{column: "description", detailPath: "descricao", fallbackPath: "nome", preferDetail: true}

var nameField = text("name:nome")

type typedProjection struct {
	columns, values, assignments, observedAssignments string
}

func projectFields(fields []typedField, detail bool, alias, payload string) typedProjection {
	var p typedProjection
	for _, field := range fields {
		if field.generated || field.custom != projected || (detail && field.listOnly) || (!detail && field.detailOnly) {
			continue
		}
		path := field.detailPath
		if !detail {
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
		if field.generated || field.custom != projected {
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

// snapshotAssignments sets every typed column of a snapshot row on conflict. A
// field with an anchor keeps the value of a live row when the new record omits
// it and the anchor column does not change.
func snapshotAssignments(fields []typedField, alias string) string {
	var assignments strings.Builder
	for _, field := range fields {
		if field.generated || field.custom != projected {
			continue
		}
		value := "excluded." + field.column
		if field.anchor != "" {
			value = "CASE WHEN excluded.raw#>'{" + field.detailPath + "}' IS NOT NULL THEN " + value +
				" WHEN " + alias + ".deleted_at IS NULL AND " + alias + "." + field.anchor + " IS NOT DISTINCT FROM excluded." +
				field.anchor + " THEN " + alias + "." + field.column + " END"
		}
		assignments.WriteString("," + field.column + "=" + value)
	}
	return assignments.String()
}

// updateAssignments sets the typed columns of a detail from the payload r of an
// UPDATE ... FROM (SELECT $n::jsonb r) statement. A value that the observation
// omits keeps the stored one.
func updateAssignments(fields []typedField, alias string) string {
	var assignments string
	for _, field := range fields {
		if !field.generated && field.custom == projected {
			assignments += "," + field.column + "=COALESCE(" + payloadValue(field, field.detailPath) + "," + alias + "." + field.column + ")"
		}
	}
	return assignments
}

// projectInsert returns the columns and values of one embedded row for an
// insert. The statement names the row r, and an embedded row has no list form.
func projectInsert(fields []typedField) typedProjection {
	var p typedProjection
	for _, field := range fields {
		if !field.generated && field.custom == projected {
			p.columns += "," + field.column
			p.values += "," + payloadValue(field, field.detailPath)
		}
	}
	return p
}

// payloadValue reads one scalar of the payload r and casts it to its column type.
func payloadValue(field typedField, path string) string {
	value := "r#>>'{" + path + "}'"
	if field.fallbackPath != "" {
		value = "COALESCE(" + value + ",r#>>'{" + field.fallbackPath + "}')"
	}
	if field.lookup != "" {
		blank := "btrim(" + value + ") = ''"
		if field.lookup == userTypeCodes.Table {
			blank += " AND " + value + " <> ''"
		}
		value = "CASE WHEN " + blank + " THEN NULL ELSE " + value + " END"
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
	if field.transform != nil {
		value = field.transform(value)
	}
	if field.lookup == taxRegimeCodes.Table || field.lookup == maritalStatusCodes.Table {
		return "NULLIF(" + value + ",0)"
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

// olistTemporal is NULL for an empty date and for the zero date.
func olistTemporal(value string) string {
	return "NULLIF(regexp_replace(" + value + "," + olistTemporalRule + ",''),'')"
}

// olistNumeric keeps the number on the percentage scale when Olist adds a % suffix.
func olistNumeric(value string) string {
	return "(CASE WHEN " + value + " ~ " + olistNumericRule + " THEN translate(" + value + ",',.%','.')" +
		" WHEN " + value + " ~ " + olistNumericPercentRule + " THEN left(" + value + ",-1)" +
		" ELSE NULLIF(" + value + ",'') END)"
}

// olistTimestamp reads a local date-time in the same business time zone as the
// other Olist observations.
func olistTimestamp(value string) string {
	value = olistTemporal(value)
	return "CASE WHEN " + value + " ~ '(Z|[+-][0-9]{2}:?[0-9]{2})$' THEN " + value + "::timestamptz ELSE " + value + "::timestamp AT TIME ZONE 'America/Sao_Paulo' END"
}

func (field typedField) listPayloadPath() string {
	if field.listPath != "" {
		return field.listPath
	}
	return field.detailPath
}

// referenceAssignment keeps a foreign key when the observation omits its field.
func referenceAssignment(alias, column, payload, path string) string {
	return observedUpsert(alias, column, payload, "'{"+path+"}'", "")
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
