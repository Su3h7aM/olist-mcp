// Package catalog describes the operations in the Olist API contract.
package catalog

import (
	"slices"
	"strconv"
	"strings"
)

//go:generate go run ./cataloggen -mode catalog -spec $OLIST_SPEC -out catalog_gen.go

// Parameter describes one query or path parameter. Type is the item type for an array.
type Parameter struct {
	Name, Type, Description string
	Enum                    []string
	Array, Required         bool
}

// Operation describes one API operation.
type Operation struct {
	ID, Method, Path, Tag, Summary string
	JSON                           bool
	List                           bool
	Query, PathParams              []Parameter
	WriteMedia                     string
}

func ByID(id string) (Operation, bool) {
	index, ok := byID[id]
	if !ok {
		return Operation{}, false
	}
	return clone(operations[index]), true
}

var byID = func() map[string]int {
	result := make(map[string]int, len(operations))
	for index, op := range operations {
		result[op.ID] = index
	}
	return result
}()

// Operations returns an independent copy of the catalog.
func Operations() []Operation {
	result := make([]Operation, len(operations))
	for i, op := range operations {
		result[i] = clone(op)
	}
	return result
}

func clone(op Operation) Operation {
	copyParams := func(in []Parameter) []Parameter {
		out := make([]Parameter, len(in))
		copy(out, in)
		for i := range out {
			out[i].Enum = append([]string(nil), out[i].Enum...)
		}
		return out
	}
	op.Query = copyParams(op.Query)
	op.PathParams = copyParams(op.PathParams)
	return op
}

// MirrorWrite reports whether the Gateway serves this catalog mutation.
func (o Operation) MirrorWrite() bool {
	switch o.Method {
	case "POST", "PUT", "PATCH", "DELETE":
		return true
	default:
		return false
	}
}

// MirrorRead reports whether the Gateway serves this catalog read.
func (o Operation) MirrorRead() bool {
	if o.Method != "GET" || o.JSON {
		return o.Method == "GET"
	}
	_, live := o.Document()
	return live
}

// Served reports whether the Gateway serves this catalog operation.
func (o Operation) Served() bool { return o.MirrorRead() || o.MirrorWrite() }

// QueryParameter finds a query parameter by name.
func (o Operation) QueryParameter(name string) (Parameter, bool) {
	for _, p := range o.Query {
		if p.Name == name {
			p.Enum = append([]string(nil), p.Enum...)
			return p, true
		}
	}
	return Parameter{}, false
}

// Valid reports whether one value has the parameter type and enum. For arrays,
// call Valid once for each item.
func (p Parameter) Valid(value string) bool {
	switch p.Type {
	case "string":
	case "integer":
		if _, err := strconv.ParseInt(value, 10, 64); err != nil {
			return false
		}
	case "number":
		if _, err := strconv.ParseFloat(value, 64); err != nil || value == "NaN" || strings.Contains(value, "Inf") {
			return false
		}
	case "boolean":
		if value != "true" && value != "false" {
			return false
		}
	default:
		return false
	}
	if len(p.Enum) == 0 {
		return true
	}
	for _, v := range p.Enum {
		if value == v {
			return true
		}
	}
	return false
}

// Find matches a method and escaped path against the catalog. Path parameters
// accept only 1 to 20 digits, including when the contract omits their type.
func Find(method, path string) (Operation, bool) {
	if !strings.HasPrefix(path, "/") {
		return Operation{}, false
	}
	parts := strings.Split(path, "/")
	for i, tmpl := range templates {
		if operations[i].Method == method && tmpl.match(parts) {
			return clone(operations[i]), true
		}
	}
	return Operation{}, false
}

// template is a path template split once at start. The segment "{}" marks a
// path parameter; literal segments never contain braces.
type template []string

const paramSegment = "{}"

// templates holds the split path of operations[i] at index i.
var templates = func() []template {
	result := make([]template, len(operations))
	for i, op := range operations {
		segments := strings.Split(op.Path, "/")
		for j, s := range segments {
			if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
				segments[j] = paramSegment
			}
		}
		result[i] = segments
	}
	return result
}()

func (t template) match(parts []string) bool {
	if len(t) != len(parts) {
		return false
	}
	for i, segment := range t {
		if segment == paramSegment {
			if !digits(parts[i]) {
				return false
			}
		} else if segment != parts[i] {
			return false
		}
	}
	return true
}

func digits(s string) bool {
	return len(s) > 0 && len(s) <= 20 && !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}

// DirectVariantCostPath returns the product cost path for a nested variant cost
// path. Both paths name the same variant product and cost IDs.
func DirectVariantCostPath(path string) (string, bool) {
	parts := strings.Split(path, "/")
	if (len(parts) != 6 && len(parts) != 7) || parts[1] != "produtos" || parts[3] != "variacoes" || parts[5] != "custos" {
		return "", false
	}
	for _, id := range []string{parts[2], parts[4]} {
		if n, err := strconv.ParseInt(id, 10, 64); err != nil || n <= 0 {
			return "", false
		}
	}
	return "/produtos/" + strings.Join(parts[4:], "/"), true
}

// EnumValues returns the codes of a contract enum scope, in contract order. The
// scope is a JSON pointer such as #/components/schemas/X/properties/y, or
// query/OperationID/name for a query parameter. An unknown scope gives nil.
func EnumValues(scope string) []string {
	return slices.Clone(enums[scope])
}
