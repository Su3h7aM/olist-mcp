// Package labels maps Olist API coded fields to human-readable labels.
package labels

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

//go:generate go run ../catalog/cataloggen -mode labels -spec $OLIST_SPEC -overrides overrides.json -out labels_gen.go -report unlabeled.md

//go:embed overrides.json
var embeddedOverridesJSON []byte

// Source identifies where a label came from.
type Source string

const (
	SourceEnumDescription Source = "x-enumDescriptions"
	SourceDescription     Source = "description"
	SourceOverride        Source = "override"
	SourceUnknown         Source = "unknown"
)

// Result is the outcome of a label lookup for one coded field value.
type Result struct {
	Code   string
	Label  string
	Known  bool
	Source Source
}

// String returns the label, or the explicit unknown text with the code.
func (r Result) String() string {
	return r.Label
}

// Entry maps one code to its label and source.
type Entry struct {
	Code   string
	Label  string
	Source Source
}

// Field describes one coded field and its known values.
type Field struct {
	Name    string
	Type    string
	Entries []Entry
}

// Override supplies a reviewed label for a code without a documented OpenAPI label.
type Override struct {
	Resource string `json:"resource,omitempty"`
	Schema   string `json:"schema,omitempty"`
	Field    string `json:"field"`
	Code     string `json:"code"`
	Label    string `json:"label"`
	Source   string `json:"source"`
}

// AuditEntry records one OpenAPI enum node for coverage reporting.
type AuditEntry struct {
	Location       string
	Kind           string // "schema", "path-parameter", or "component-parameter"
	Resource       string
	Schema         string
	Field          string
	Type           string
	LabelSource    Source // SourceEnumDescription, SourceDescription, or ""
	DirectXEnum    bool   // true when x-enumDescriptions sits directly on the enum schema
	Codes          []string
	UnlabeledCodes []string
}

// UnlabeledEnum lists one OpenAPI enum that still has unlabeled codes after overrides.
type UnlabeledEnum struct {
	Location       string
	Kind           string
	Resource       string
	Schema         string
	Field          string
	Type           string
	UnlabeledCodes []string
}

type overrideFile struct {
	Entries []Override `json:"entries"`
}

// ParseOverrides parses and validates a reviewed overrides JSON document.
func ParseOverrides(data []byte) ([]Override, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var f overrideFile
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("parse overrides: %w", err)
	}
	if err := validateOverrides(f.Entries); err != nil {
		return nil, err
	}
	return f.Entries, nil
}

// FormatOverrides formats overrides deterministically as JSON.
func FormatOverrides(entries []Override) ([]byte, error) {
	if err := validateOverrides(entries); err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []Override{}
	}
	data, err := json.MarshalIndent(overrideFile{Entries: entries}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func validateOverrides(entries []Override) error {
	seen := make(map[overrideKey]struct{}, len(entries))
	for i, e := range entries {
		res := normalizeResource(e.Resource)
		if res != e.Resource {
			return fmt.Errorf("override[%d]: resource %q must not have leading or trailing slashes", i, e.Resource)
		}
		if e.Resource == "" && e.Schema == "" {
			return fmt.Errorf("override[%d]: resource or schema is required", i)
		}
		if strings.TrimSpace(e.Field) == "" {
			return fmt.Errorf("override[%d]: field is required", i)
		}
		if strings.TrimSpace(e.Label) == "" {
			return fmt.Errorf("override[%d]: label is required", i)
		}
		if strings.TrimSpace(e.Source) == "" {
			return fmt.Errorf("override[%d]: source is required", i)
		}
		key := overrideKey{resource: e.Resource, schema: e.Schema, field: e.Field, code: e.Code}
		if _, dup := seen[key]; dup {
			return fmt.Errorf("override[%d]: duplicate entry for (%q, %q, %q, %q)", i, e.Resource, e.Schema, e.Field, e.Code)
		}
		seen[key] = struct{}{}
		if i > 0 && compareOverride(entries[i-1], e) >= 0 {
			return fmt.Errorf("override[%d]: entries must be sorted by resource, schema, field, code", i)
		}
	}
	return nil
}

type overrideKey struct {
	resource, schema, field, code string
}

func compareOverride(a, b Override) int {
	if c := strings.Compare(a.Resource, b.Resource); c != 0 {
		return c
	}
	if c := strings.Compare(a.Schema, b.Schema); c != 0 {
		return c
	}
	if c := strings.Compare(a.Field, b.Field); c != 0 {
		return c
	}
	return strings.Compare(a.Code, b.Code)
}

type fieldKey struct {
	scope string
	field string
}

// Catalog holds the immutable label lookup tables.
type Catalog struct {
	resources map[fieldKey]map[string]Entry
	schemas   map[fieldKey]map[string]Entry
	resList   map[string][]Field
	schList   map[string][]Field
	overrides []Override
}

var defaultCatalog = mustDefault()

func mustDefault() *Catalog {
	overrides, err := ParseOverrides(embeddedOverridesJSON)
	if err != nil {
		panic("labels: invalid embedded overrides.json: " + err.Error())
	}
	c, err := New(overrides)
	if err != nil {
		panic("labels: build default catalog: " + err.Error())
	}
	return c
}

// Default returns the package catalog built from the generated OpenAPI data and
// embedded overrides.json.
func Default() *Catalog {
	return defaultCatalog
}

// New builds a Catalog from the generated OpenAPI data plus reviewed overrides.
func New(overrides []Override) (*Catalog, error) {
	if err := validateOverrides(overrides); err != nil {
		return nil, err
	}
	c := &Catalog{
		resources: make(map[fieldKey]map[string]Entry),
		schemas:   make(map[fieldKey]map[string]Entry),
		resList:   make(map[string][]Field),
		schList:   make(map[string][]Field),
		overrides: slices.Clone(overrides),
	}
	for res, fields := range resourceFields {
		copied := make([]Field, len(fields))
		for i, f := range fields {
			f.Entries = slices.Clone(f.Entries)
			copied[i] = f
			m := make(map[string]Entry, len(f.Entries))
			for _, e := range f.Entries {
				m[e.Code] = e
			}
			c.resources[fieldKey{scope: res, field: f.Name}] = m
		}
		c.resList[res] = copied
	}
	for sch, fields := range schemaFields {
		copied := make([]Field, len(fields))
		for i, f := range fields {
			f.Entries = slices.Clone(f.Entries)
			copied[i] = f
			m := make(map[string]Entry, len(f.Entries))
			for _, e := range f.Entries {
				m[e.Code] = e
			}
			c.schemas[fieldKey{scope: sch, field: f.Name}] = m
		}
		c.schList[sch] = copied
	}
	for i, o := range overrides {
		if o.Resource != "" {
			if err := applyOverride(c.resources, c.resList, o.Resource, o.Field, o.Code, o.Label); err != nil {
				return nil, fmt.Errorf("override[%d]: %w", i, err)
			}
		}
		if o.Schema != "" {
			if err := applyOverride(c.schemas, c.schList, o.Schema, o.Field, o.Code, o.Label); err != nil {
				return nil, fmt.Errorf("override[%d]: %w", i, err)
			}
		}
	}
	return c, nil
}

func applyOverride(index map[fieldKey]map[string]Entry, lists map[string][]Field, scope, field, code, label string) error {
	fk := fieldKey{scope: scope, field: field}
	m, ok := index[fk]
	if !ok {
		m = make(map[string]Entry)
		index[fk] = m
	}
	if existing, exists := m[code]; exists && existing.Label != "" {
		return fmt.Errorf("(%q, %q, %q) already has documented label %q from %s", scope, field, code, existing.Label, existing.Source)
	}
	entry := Entry{Code: code, Label: label, Source: SourceOverride}
	m[code] = entry

	fields := lists[scope]
	for i := range fields {
		if fields[i].Name != field {
			continue
		}
		for j := range fields[i].Entries {
			if fields[i].Entries[j].Code == code {
				fields[i].Entries[j] = entry
				return nil
			}
		}
		fields[i].Entries = append(fields[i].Entries, entry)
		slices.SortFunc(fields[i].Entries, func(a, b Entry) int { return strings.Compare(a.Code, b.Code) })
		return nil
	}
	lists[scope] = append(fields, Field{Name: field, Entries: []Entry{entry}})
	slices.SortFunc(lists[scope], func(a, b Field) int { return strings.Compare(a.Name, b.Name) })
	return nil
}

// Lookup looks up a label by resource, field, and code in the default catalog.
func Lookup(resource, field, code string) Result {
	return defaultCatalog.Lookup(resource, field, code)
}

// LookupInt looks up a label for an integer code in the default catalog.
func LookupInt(resource, field string, code int) Result {
	return defaultCatalog.LookupInt(resource, field, code)
}

// LookupSchema looks up a label by OpenAPI schema name, field, and code in the
// default catalog.
func LookupSchema(schema, field, code string) Result {
	return defaultCatalog.LookupSchema(schema, field, code)
}

// Lookup looks up a label by resource, field, and code. Unknown or unlabeled
// codes return Result with Known=false, Source=SourceUnknown, Code=code, and
// Label="unknown (<code>)".
func (c *Catalog) Lookup(resource, field, code string) Result {
	return lookupIn(c.resources, normalizeResource(resource), field, code)
}

// LookupInt looks up a label for an integer code.
func (c *Catalog) LookupInt(resource, field string, code int) Result {
	return c.Lookup(resource, field, strconv.Itoa(code))
}

// LookupSchema looks up a label by OpenAPI schema name, field, and code.
func (c *Catalog) LookupSchema(schema, field, code string) Result {
	return lookupIn(c.schemas, schema, field, code)
}

func lookupIn(index map[fieldKey]map[string]Entry, scope, field, code string) Result {
	if m, ok := index[fieldKey{scope: scope, field: field}]; ok {
		if e, ok := m[code]; ok && e.Label != "" {
			return Result{
				Code:   code,
				Label:  e.Label,
				Known:  true,
				Source: e.Source,
			}
		}
	}
	return unknownResult(code)
}

func unknownResult(code string) Result {
	return Result{
		Code:   code,
		Label:  "unknown (" + code + ")",
		Known:  false,
		Source: SourceUnknown,
	}
}

func normalizeResource(resource string) string {
	return strings.Trim(resource, "/")
}

// Resources returns all sorted resource names in the catalog.
func (c *Catalog) Resources() []string {
	out := make([]string, 0, len(c.resList))
	for k := range c.resList {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Fields returns an independent copy of the fields for one resource.
func (c *Catalog) Fields(resource string) []Field {
	return cloneFields(c.resList[normalizeResource(resource)])
}

// Schemas returns all sorted schema names in the catalog.
func (c *Catalog) Schemas() []string {
	out := make([]string, 0, len(c.schList))
	for k := range c.schList {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// SchemaFields returns an independent copy of the fields for one schema.
func (c *Catalog) SchemaFields(schema string) []Field {
	return cloneFields(c.schList[schema])
}

func cloneFields(in []Field) []Field {
	out := make([]Field, len(in))
	for i, f := range in {
		f.Entries = slices.Clone(f.Entries)
		out[i] = f
	}
	return out
}

// AuditEntries returns an independent copy of all OpenAPI enum audit records.
func AuditEntries() []AuditEntry {
	out := make([]AuditEntry, len(auditEntries))
	for i, a := range auditEntries {
		a.Codes = slices.Clone(a.Codes)
		a.UnlabeledCodes = slices.Clone(a.UnlabeledCodes)
		out[i] = a
	}
	return out
}

// Unlabeled returns every OpenAPI enum that still has unlabeled codes after
// applying the catalog's overrides.
func (c *Catalog) Unlabeled() []UnlabeledEnum {
	return computeUnlabeled(auditEntries, c.overrides)
}

func computeUnlabeled(audit []AuditEntry, overrides []Override) []UnlabeledEnum {
	resOv := make(map[overrideKey]struct{}, len(overrides))
	schOv := make(map[overrideKey]struct{}, len(overrides))
	for _, o := range overrides {
		if o.Resource != "" {
			resOv[overrideKey{resource: o.Resource, field: o.Field, code: o.Code}] = struct{}{}
		}
		if o.Schema != "" {
			schOv[overrideKey{schema: o.Schema, field: o.Field, code: o.Code}] = struct{}{}
		}
	}
	var out []UnlabeledEnum
	for _, a := range audit {
		if len(a.UnlabeledCodes) == 0 {
			continue
		}
		var remaining []string
		for _, code := range a.UnlabeledCodes {
			if a.Resource != "" {
				if _, ok := resOv[overrideKey{resource: a.Resource, field: a.Field, code: code}]; ok {
					continue
				}
			}
			if a.Schema != "" {
				if _, ok := schOv[overrideKey{schema: a.Schema, field: a.Field, code: code}]; ok {
					continue
				}
			}
			remaining = append(remaining, code)
		}
		if len(remaining) > 0 {
			out = append(out, UnlabeledEnum{
				Location:       a.Location,
				Kind:           a.Kind,
				Resource:       a.Resource,
				Schema:         a.Schema,
				Field:          a.Field,
				Type:           a.Type,
				UnlabeledCodes: remaining,
			})
		}
	}
	return out
}

// RenderUnlabeledReport renders the deterministic Markdown report of all
// OpenAPI enum nodes and every enum that remains without labels.
func RenderUnlabeledReport(specSHA256 string, audit []AuditEntry, overrides []Override) (string, error) {
	if specSHA256 == "" {
		return "", errors.New("empty spec SHA-256")
	}
	if err := validateOverrides(overrides); err != nil {
		return "", err
	}

	var directX, parentX, fromDesc, specUnlabeled int
	for _, a := range audit {
		switch {
		case a.LabelSource == SourceEnumDescription && a.DirectXEnum:
			directX++
		case a.LabelSource == SourceEnumDescription:
			parentX++
		case a.LabelSource == SourceDescription:
			fromDesc++
		}
		if len(a.UnlabeledCodes) > 0 {
			specUnlabeled++
		}
	}
	unlabeled := computeUnlabeled(audit, overrides)

	var b strings.Builder
	b.WriteString("# Unlabeled OpenAPI enums\n\n")
	b.WriteString("Generated by `cataloggen -mode labels`. Do not edit by hand.\n\n")
	fmt.Fprintf(&b, "OpenAPI SHA-256: `%s`\n\n", specSHA256)
	b.WriteString("## Summary\n\n")
	b.WriteString("| Metric | Count |\n")
	b.WriteString("| --- | ---: |\n")
	fmt.Fprintf(&b, "| Total OpenAPI enum nodes | %d |\n", len(audit))
	fmt.Fprintf(&b, "| Labeled from `x-enumDescriptions` (direct on schema) | %d |\n", directX)
	fmt.Fprintf(&b, "| Labeled from `x-enumDescriptions` (on parent parameter) | %d |\n", parentX)
	fmt.Fprintf(&b, "| Labeled from field `description` | %d |\n", fromDesc)
	fmt.Fprintf(&b, "| Unlabeled in OpenAPI before overrides | %d |\n", specUnlabeled)
	fmt.Fprintf(&b, "| Reviewed override entries (`overrides.json`) | %d |\n", len(overrides))
	fmt.Fprintf(&b, "| Enums still missing labels after overrides | %d |\n", len(unlabeled))
	b.WriteString("\n")
	fmt.Fprintf(&b, "Note on count difference vs council (89 of 190): %d enum nodes lack a direct `x-enumDescriptions` property on the schema object itself, but %d of those are OpenAPI parameters whose parent parameter object carries `x-enumDescriptions`, and %d more document their codes in `description`. That leaves %d enum nodes without documented labels in the OpenAPI document.\n\n",
		len(audit)-directX, parentX, fromDesc, specUnlabeled)

	b.WriteString("## Enums without labels\n\n")
	if len(unlabeled) == 0 {
		b.WriteString("None.\n")
		return b.String(), nil
	}
	b.WriteString("| Location | Kind | Resource | Schema | Field | Type | Unlabeled codes |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- |\n")
	for _, u := range unlabeled {
		codes := make([]string, len(u.UnlabeledCodes))
		for i, c := range u.UnlabeledCodes {
			codes[i] = strconv.Quote(c)
		}
		res := u.Resource
		if res == "" {
			res = "-"
		}
		sch := u.Schema
		if sch == "" {
			sch = "-"
		}
		typ := u.Type
		if typ == "" {
			typ = "-"
		}
		fmt.Fprintf(&b, "| `%s` | %s | `%s` | `%s` | `%s` | %s | %s |\n",
			u.Location, u.Kind, res, sch, u.Field, typ, strings.Join(codes, ", "))
	}
	return b.String(), nil
}
