// Package vocabulary maps documented Olist names to reviewed Gateway names.
package vocabulary

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/Su3h7aM/olist-mcp/internal/catalog/naming"
	"github.com/Su3h7aM/olist-mcp/internal/labels"
)

// Kind identifies a namespace. Scope identifies a member set within it.
type Kind string

const (
	Resource      Kind = "resource"
	Table         Kind = "table"
	Path          Kind = "path"
	Operation     Kind = "operation"
	Module        Kind = "module"
	Query         Kind = "query"
	PathParameter Kind = "path_parameter"
	Field         Kind = "field"
	Enum          Kind = "enum"
	Relation      Kind = "relation"
	Filter        Kind = "filter"
	LabelReview   Kind = "label"
)

// Key identifies an upstream name within its namespace and scope.
type Key struct {
	Kind  Kind
	Scope string
	Olist string
}

func (k Key) String() string {
	if k.Scope == "" {
		return fmt.Sprintf("%s %q", k.Kind, k.Olist)
	}
	return fmt.Sprintf("%s %s %q", k.Kind, k.Scope, k.Olist)
}

// Item is one name found in the pinned contract, or a Gateway-owned name.
// Label and LabelScope link enum codes to the one reviewed label catalog.
// A Table item is keyed by the upstream name its table loads from: a resource
// path, or a parent path and a field path when the contract has no route.
type Item struct {
	Key
	Collection   bool
	PathResource string
	Suffix       string
	Label        string
	LabelScope   labels.CodeScope
}

//go:generate go run ../catalog/cataloggen -mode vocabulary -spec $OLIST_SPEC -out vocabulary_gen.go -review overrides.tsv -docs ../../docs/olist-api.md

//go:embed overrides.tsv
var review string

var dictionary = sync.OnceValue(func() *Dictionary {
	dict, _, err := ReviewInventory(inventory, review)
	if err != nil {
		panic("vocabulary: " + err.Error())
	}
	return dict
})

// English returns the reviewed name for an upstream name in the given scope.
func English(kind Kind, scope, olist string) (string, bool) {
	return dictionary().English(kind, scope, olist)
}

// Olist returns the upstream name for a reviewed name in the given scope.
// A name shared by several upstream sources has no reverse lookup.
func Olist(kind Kind, scope, english string) (string, bool) {
	return dictionary().Olist(kind, scope, english)
}

// TableOf returns the reviewed table name of an upstream source: a resource
// path, or a parent path and a field path when the contract has no route.
func TableOf(source string) (string, bool) {
	if name, ok := English(Table, "", source); ok {
		return name, true
	}
	index := strings.LastIndexByte(source, '/')
	if index < 0 {
		return "", false
	}
	return English(Table, source[:index], source[index+1:])
}

// Inventory returns a copy of the generated coverage inventory.
func Inventory() []Item {
	return slices.Clone(inventory)
}

// Dictionary holds the forward and reverse maps for reviewed names.
type Dictionary struct {
	forward map[Key]string
	reverse map[Key]string
}

func (d *Dictionary) English(kind Kind, scope, olist string) (string, bool) {
	value, ok := d.forward[Key{kind, scope, olist}]
	return value, ok
}

func (d *Dictionary) Olist(kind Kind, scope, english string) (string, bool) {
	value, ok := d.reverse[Key{kind, scope, english}]
	return value, ok && (kind != Table || value != "")
}

// sharedTables lists the tables that more than one upstream source supplies by
// design. All other tables have one source. A child source is its parent path and
// its field path.
var sharedTables = map[string][]string{
	"contacts":      {"contatos", "transportador"},
	"payment_forms": {"formas-pagamento", "formas-recebimento"},
	"product_costs": {"produtos/custos", "produtos/variacoes/custos"},
	"products":      {"produtos", "produtos/variacoes"},
}

// tableSource names the upstream source of a table row.
func tableSource(scope, olist string) string {
	if scope == "" {
		return olist
	}
	return scope + "/" + olist
}

// sharesTable reports whether a source is an allowed source of a shared table.
func sharesTable(table, source string) bool {
	return slices.Contains(sharedTables[table], source)
}

func (d *Dictionary) add(key Key, english string) error {
	if key.Kind == Module {
		d.forward[key] = english
		return nil
	}
	reverse := Key{key.Kind, key.Scope, english}
	if other, exists := d.reverse[reverse]; exists && other != key.Olist {
		// An empty source marks a table that two allowed sources already share.
		if key.Kind != Table || !sharesTable(english, tableSource(key.Scope, key.Olist)) ||
			other != "" && !sharesTable(english, tableSource(key.Scope, other)) {
			return fmt.Errorf("%s and %q both map to %q", key, other, english)
		}
		d.forward[key] = english
		d.reverse[reverse] = ""
		return nil
	}
	d.forward[key] = english
	d.reverse[reverse] = key.Olist
	return nil
}

func validName(item Item, name string) bool {
	if item.Kind == Table {
		// A top-level table is plural; a child table carries a shape name.
		return naming.Slug(name) && (item.Scope != "" || plural(name))
	}
	if item.Kind == Resource {
		parts := strings.Split(name, "/")
		if len(parts) != strings.Count(item.Olist, "/")+1 || !plural(parts[0]) || (item.Collection && !plural(parts[len(parts)-1])) {
			return false
		}
		for _, part := range parts {
			if !naming.Slug(part) {
				return false
			}
		}
		return true
	}
	return naming.Slug(name) && (item.Suffix == "" || strings.HasSuffix(name, item.Suffix))
}

func plural(name string) bool {
	return (strings.HasSuffix(name, "s") && !strings.HasSuffix(name, "ss")) ||
		strings.HasSuffix(name, "_people") || name == "people"
}

// route translates the resource segments and the placeholders of a path template.
func (d *Dictionary) route(item Item) (name, shape string, ok bool) {
	resources, ok := d.English(Resource, "", item.PathResource)
	if !ok {
		return "", "", false
	}
	literals := strings.Split(resources, "/")
	parts := strings.Split(strings.TrimPrefix(item.Olist, "/"), "/")
	shapes := make([]string, len(parts))
	for i, part := range parts {
		if strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}") {
			param, ok := d.English(PathParameter, item.Olist, part[1:len(part)-1])
			if !ok {
				return "", "", false
			}
			parts[i], shapes[i] = "{"+param+"}", "{}"
		} else {
			parts[i], shapes[i] = literals[0], literals[0]
			literals = literals[1:]
		}
	}
	return "/" + strings.Join(parts, "/"), "/" + strings.Join(shapes, "/"), true
}
