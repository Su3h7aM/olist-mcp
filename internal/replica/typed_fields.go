package replica

import "strings"

// typedField maps a scalar to its JSON path in the list and detail responses.
// An empty list path uses the detail path. The flags limit a field to one response.
type typedField struct {
	column, cast, detailPath, listPath string
	detailOnly, listOnly               bool
	enum, listEnum                     string
	// Custom enum writers apply their own observation guards.
	customEnum bool
	enumSQL    func(string) string
	transform  func(string) string
}

type typedProjection struct {
	columns, values, assignments, observedAssignments string
}

func projectFields(fields []typedField, detail bool, alias, payload string) typedProjection {
	var p typedProjection
	for _, field := range fields {
		if field.customEnum || (detail && field.listOnly) {
			continue
		}
		path := field.detailPath
		if !detail {
			if field.detailOnly {
				continue
			}
			if field.listPath != "" {
				path = field.listPath
			}
		}
		key := "'{" + path + "}'"
		value := payloadValue(field, path)
		p.columns += "," + field.column
		p.values += "," + value
		p.assignments += "," + observedUpsert(alias, field.column, payload, key)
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
		if field.customEnum {
			continue
		}
		value := "excluded." + field.column
		assignments += "," + field.column + "=CASE WHEN " + value + " IS NOT NULL AND " +
			alias + ".revision <= excluded.revision THEN " + value + " ELSE " + alias + "." + field.column + " END"
	}
	return assignments
}

// projectInsert returns the columns and values of one embedded row for an
// insert. The statement names the row r, and an embedded row has no list form.
func projectInsert(fields []typedField) typedProjection {
	var p typedProjection
	for _, field := range fields {
		if field.customEnum {
			continue
		}
		p.columns += "," + field.column
		p.values += "," + payloadValue(field, field.detailPath)
	}
	return p
}

// payloadValue reads one scalar of the payload r and casts it to its column type.
func payloadValue(field typedField, path string) string {
	value := "r#>>'{" + path + "}'"
	switch field.cast {
	case "":
	case "date":
		// to_date also reads a competence month (YYYY-MM) as its first day.
		value = "to_date(" + olistTemporal(value) + ",'YYYY-MM-DD')"
	case "timestamp", "timestamptz":
		value = olistTemporal(value) + "::" + field.cast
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

// olistTemporal is NULL for an empty date and for the zero date (0000-00-00,
// 0000-00) that Olist writes when a date is not set; PostgreSQL has no year 0.
func olistTemporal(value string) string {
	return "NULLIF(regexp_replace(" + value + ",'^0000-00.*$',''),'')"
}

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
	return observedUpsert(alias, column, payload, "'{"+strings.Join(path, ",")+"}'")
}

func observedUpsert(alias, column, payload, path string) string {
	guard := ""
	if payload == "list_item" {
		guard = " AND " + alias + ".revision <= excluded.list_revision"
	}
	return assignObserved(column, "excluded."+payload, path, "excluded."+column, alias, guard)
}

func assignObserved(column, source, path, value, alias, guard string) string {
	return column + "=CASE WHEN " + source + "#>" + path + " IS NOT NULL" + guard + " THEN " + value + " ELSE " + alias + "." + column + " END"
}
