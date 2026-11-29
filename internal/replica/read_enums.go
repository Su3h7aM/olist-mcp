package replica

// ReadEnum describes an enum column and whether ingestion already stores its slug.
type ReadEnum struct {
	Scope string
	Slug  bool
}

// ReadEnums gives the contract scopes for enum projections. The vocabulary
// supplies the values and labels in each scope.
func (r ResourceSpec) ReadEnums() map[string]ReadEnum {
	enums := make(map[string]ReadEnum)
	for _, field := range r.typedFields {
		if field.enum != "" {
			enums[field.column] = ReadEnum{Scope: field.enum, Slug: field.customEnum || field.enumSQL != nil}
		}
	}
	return enums
}
