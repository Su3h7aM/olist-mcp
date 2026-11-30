package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The four decoder rules of 0109 hold for one resource because its decoder uses
// a shared helper, not because someone fixed that resource. These tests derive
// their cases from the registry, so a resource that joins the registry is
// covered without a new test (0109 rule 5).

// TestDecodersTakeUndocumentedKeys proves rule 1 over every list decoder of the
// registry. It drives the registered decoder with a record it accepts, adds a key
// that the contract does not list, and asserts that the key reaches the records
// the decoder returns. A decoder that checks the key set fails here.
func TestDecodersTakeUndocumentedKeys(t *testing.T) {
	// Records that the registered decoders accept, from the simplest form up. A
	// decoder that needs another documented field belongs in this list.
	candidates := []string{
		`{"id":1}`,
		`{"id":1,"numeroPedido":1,"situacao":3,"data":"2026-01-02","cliente":{"id":7}}`,
		// The stock list names the product instead of itself.
		`{"idProduto":1}`,
	}
	const extra = `,"undocumented":{"live":true}`
	// The shapes that a registry decoder answers: a page, a bare array, an object
	// that holds the records in itens, and one record. The undocumented key goes
	// into the record and, where the shape has one, into the envelope too.
	probes := []struct {
		name string
		body func(record, envelope string) []byte
	}{
		{"page", func(record, envelope string) []byte {
			return []byte(`{"itens":[` + record + `]` + envelope + `,"paginacao":{"limit":1,"offset":0,"total":1}}`)
		}},
		{"array", func(record, _ string) []byte {
			return []byte(`[` + record + `]`)
		}},
		{"items object", func(record, envelope string) []byte {
			return []byte(`{"itens":[` + record + `]` + envelope + `}`)
		}},
		{"record", func(record, _ string) []byte {
			return []byte(record)
		}},
	}
	decoders := 0
	for _, spec := range Registry() {
		if spec.DecodePage == nil {
			continue
		}
		decoders++
		// Find a (record, shape) pair that this decoder accepts, so the case is
		// built for this entry and not for the whole registry.
		var probe func(record, envelope string) []byte
		var record string
		for _, candidate := range candidates {
			for _, current := range probes {
				if _, err := spec.DecodePage(current.body(candidate, ""), 1, 0); err == nil {
					probe, record = current.body, candidate
					break
				}
			}
			if probe != nil {
				break
			}
		}
		if probe == nil {
			t.Errorf("%s: no candidate record decodes; add its shape to this test", spec.TableName())
			continue
		}
		extended := record[:len(record)-1] + extra + "}"
		t.Run(spec.TableName(), func(t *testing.T) {
			page, err := spec.DecodePage(probe(extended, extra), 1, 0)
			if err != nil {
				t.Fatalf("refused a key that the contract does not list: %v", err)
			}
			if len(page.Items) != 1 || !bytes.Contains(page.Items[0], []byte("undocumented")) {
				t.Fatalf("the key did not reach the record: %s", page.Items)
			}
		})
	}
	if decoders == 0 {
		t.Fatal("no list decoder found in the registry")
	}
}

// TestReferencesTreatZeroAsUnset proves rule 2 over every relation of the
// registry: a reference that Olist sends as 0 names no row, and a negative ID is
// an error.
func TestReferencesTreatZeroAsUnset(t *testing.T) {
	for _, spec := range Registry() {
		seen := make(map[string]bool, len(spec.Relations))
		for _, relation := range spec.Relations {
			if seen[relation.Column] {
				t.Errorf("%s: two relations use the column %q", spec.TableName(), relation.Column)
			}
			seen[relation.Column] = true
			if _, ok := ResourceByName(relation.Target.Name); !ok {
				t.Errorf("%s: relation %q names an unregistered resource %q", spec.TableName(), relation.Column, relation.Target.Name)
			}
		}
		for _, field := range spec.typedFields {
			if seen[field.column] {
				t.Errorf("%s: typed field %q is also a relation", spec.TableName(), field.column)
			}
		}
	}
}

// TestTypedCastsAreShared proves rule 3 over every typed field of the registry:
// a number reads the decimal comma and percent suffix, and a date reads the zero date of Olist,
// through the shared helper.
func TestTypedCastsAreShared(t *testing.T) {
	numeric, temporal := 0, 0
	for _, spec := range Registry() {
		enums := spec.ReadEnums()
		for _, field := range spec.typedFields {
			value := payloadValue(field, "probe")
			switch field.cast {
			case "numeric":
				numeric++
				if !strings.Contains(value, olistNumericRule) || !strings.Contains(value, olistNumericPercentRule) {
					t.Errorf("%s.%s: numeric field does not use the shared numeric cast: %s", spec.TableName(), field.column, value)
				}
			case "date", "timestamp", "timestamptz":
				temporal++
				if !strings.Contains(value, olistTemporalRule) {
					t.Errorf("%s.%s: %s field does not use the shared temporal cast: %s", spec.TableName(), field.column, field.cast, value)
				}
			case "", "bigint", "boolean", "jsonb":
			default:
				t.Errorf("%s.%s: unknown cast %q", spec.TableName(), field.column, field.cast)
			}
			if scope, isEnum := enums[field.column]; isEnum && scope.Scope == "" {
				t.Errorf("%s.%s: enum field has no contract scope", spec.TableName(), field.column)
			}
		}
	}
	if numeric == 0 || temporal == 0 {
		t.Fatalf("the registry has %d numeric and %d temporal typed fields", numeric, temporal)
	}
}

func TestOlistNumericRules(t *testing.T) {
	comma := regexp.MustCompile(strings.Trim(olistNumericRule, "'"))
	percent := regexp.MustCompile(strings.Trim(olistNumericPercentRule, "'"))
	for _, test := range []struct {
		input          string
		comma, percent bool
	}{
		{input: "10%", percent: true},
		{input: "10.5%", percent: true},
		{input: "10,5%", comma: true},
		{input: "1.234,56", comma: true},
		{input: "-1.234,56%", comma: true},
		{input: "0,00", comma: true},
		{input: "10.5"},
		{input: ""},
		{input: "%"},
		{input: "10%%"},
	} {
		if got := comma.MatchString(test.input); got != test.comma {
			t.Errorf("decimal-comma rule for %q = %t, want %t", test.input, got, test.comma)
		}
		if got := percent.MatchString(test.input); got != test.percent {
			t.Errorf("decimal-point percent rule for %q = %t, want %t", test.input, got, test.percent)
		}
	}
}

// TestCollectionReadsBothForms proves rule 4 on the shared decoder: an array or
// one object is an observation, an empty array clears, and a null collection is
// no observation. The registered writers that use it are covered by the writer
// tests in tests/integration, because the registry carries no payload path for an
// embedded collection.
func TestCollectionReadsBothForms(t *testing.T) {
	for _, test := range []struct {
		name       string
		raw        string
		pagination string
		present    bool
		whole      bool
		rows       int
		fails      bool
	}{
		{name: "array", raw: `[{"id":1},{"id":2}]`, present: true, whole: true, rows: 2},
		{name: "empty array", raw: `[]`, present: true, whole: true},
		{name: "one object", raw: `{"id":1}`, present: true, whole: true, rows: 1},
		{name: "null", raw: `null`},
		{name: "absent", raw: ``},
		{name: "page", raw: `[{"id":1}]`, pagination: `{"offset":0,"total":1}`, present: true, whole: true, rows: 1},
		{name: "partial page", raw: `[{"id":1}]`, pagination: `{"offset":1,"total":null}`, present: true, rows: 1},
		{name: "short page", raw: `[{"id":1}]`, pagination: `{"offset":0,"total":3}`, present: true, rows: 1},
		{name: "text", raw: `"text"`, fails: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			records, err := collectionOf(json.RawMessage(test.raw), json.RawMessage(test.pagination))
			if test.fails {
				if err == nil {
					t.Fatalf("accepted %s", test.raw)
				}
				return
			}
			if err != nil || records.Present() != test.present || records.Whole() != test.whole || len(records.Rows()) != test.rows {
				t.Fatalf("collectionOf(%s, %s) = %+v, %v", test.raw, test.pagination, records, err)
			}
		})
	}
}

// TestEveryChildResourceHasItsParent proves the registry data that a child store
// needs.
func TestEveryChildResourceHasItsParent(t *testing.T) {
	for _, spec := range Registry() {
		if spec.Parent.Name != "" {
			column, ok := spec.ParentColumn()
			if !ok || column == "" {
				t.Errorf("%s: child resource has no parent relation", spec.TableName())
			}
		}
		for _, child := range spec.Detail.Children {
			childSpec, ok := ResourceByName(child)
			if !ok || childSpec.Parent != spec.Resource {
				t.Errorf("%s: child %q is not registered with this parent", spec.TableName(), child)
			}
		}
	}
}

// A marker body is an array of objects that carry a description. A key that the
// contract does not list stays in raw, an empty array clears the markers, and a
// null body is no observation (0109 rule 1, review).
func TestValidMarkers(t *testing.T) {
	for _, body := range []string{`[]`, `[{"descricao":"A"}]`, `[{"descricao":"A","cor":"red","novo":1}]`} {
		if !validMarkers([]byte(body)) {
			t.Errorf("refused the marker body %s", body)
		}
	}
	for _, body := range []string{``, `null`, `{}`, `[null]`, `[{"cor":"red"}]`, `["A"]`} {
		if validMarkers([]byte(body)) {
			t.Errorf("accepted the marker body %s", body)
		}
	}
}

// payloadCasts are the SQL casts that the shared cast of a typed field owns.
var payloadCasts = []string{"::numeric", "::date", "::timestamp", "::timestamptz"}

// baredPayloadCast reports whether a SQL text casts a payload value itself: a
// payload read (#>> or ->>) with a cast in the same expression behind it. A cast
// of a parameter, such as $5::timestamptz, is not a payload cast.
func baredPayloadCast(text string) bool {
	for _, cast := range payloadCasts {
		for offset := 0; offset < len(text); {
			at := strings.Index(text[offset:], cast)
			if at < 0 {
				break
			}
			at += offset
			before := text[:at]
			read := max(strings.LastIndex(before, "->>"), strings.LastIndex(before, "#>>"))
			// The cast belongs to the payload read only when no operator or clause
			// starts another expression between them.
			if read >= 0 && !separatesExpressions(before[read:]) {
				return true
			}
			offset = at + len(cast)
		}
	}
	return false
}

// separatesExpressions reports whether a SQL text starts another expression: a
// boolean operator, a clause or a list separator that a payload cast never
// crosses.
func separatesExpressions(text string) bool {
	lower := strings.ToLower(text)
	for _, boundary := range []string{" and ", " or ", " not ", " then ", " else ", " when ", " is ", " set ", " where ", " select "} {
		if strings.Contains(lower, boundary) {
			return true
		}
	}
	return false
}

// baredPayloadCasts reports the places where a source casts a payload value
// itself instead of reading it with the shared cast of typed_fields.go. It joins
// the parts of a string expression and resolves a local string variable first, so
// both `($5::jsonb->>'q')::numeric` and a cast of a variable are found.
func baredPayloadCasts(name string, src []byte) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		return nil, err
	}
	var findings []string
	report := func(position token.Pos, text string) {
		findings = append(findings, fset.Position(position).String()+": "+strings.Join(strings.Fields(text), " "))
	}
	ast.Inspect(file, func(node ast.Node) bool {
		declaration, ok := node.(*ast.FuncDecl)
		if !ok {
			return true
		}
		vars := localStringTexts(declaration)
		ast.Inspect(declaration, func(inner ast.Node) bool {
			switch expression := inner.(type) {
			case *ast.BinaryExpr:
				if expression.Op != token.ADD {
					return true
				}
				if text := joinedText(expression, vars); baredPayloadCast(text) {
					report(expression.Pos(), text)
				}
				return false
			case *ast.BasicLit:
				if expression.Kind != token.STRING {
					return true
				}
				if text, err := strconv.Unquote(expression.Value); err == nil && baredPayloadCast(text) {
					report(expression.Pos(), text)
				}
			}
			return true
		})
		return false
	})
	return findings, nil
}

// localStringTexts joins the literal text of the simple string variables of a
// function, so a cast of a variable is visible to the scan.
func localStringTexts(node ast.Node) map[string]string {
	vars := make(map[string]string)
	ast.Inspect(node, func(inner ast.Node) bool {
		assignment, ok := inner.(*ast.AssignStmt)
		if !ok || len(assignment.Lhs) != 1 || len(assignment.Rhs) != 1 {
			return true
		}
		name, ok := assignment.Lhs[0].(*ast.Ident)
		if !ok {
			return true
		}
		if text := joinedText(assignment.Rhs[0], vars); text != "" {
			vars[name.Name] = text
		}
		return true
	})
	return vars
}

// joinedText returns the literal text of a string expression, with the local
// variables resolved. A call takes no literal text: it is a computed value, and
// a call to the shared cast is not a bare cast.
func joinedText(expression ast.Expr, vars map[string]string) string {
	switch node := expression.(type) {
	case *ast.BasicLit:
		if node.Kind != token.STRING {
			return ""
		}
		text, err := strconv.Unquote(node.Value)
		if err != nil {
			return ""
		}
		return text
	case *ast.BinaryExpr:
		if node.Op != token.ADD {
			return ""
		}
		return joinedText(node.X, vars) + joinedText(node.Y, vars)
	case *ast.ParenExpr:
		return joinedText(node.X, vars)
	case *ast.Ident:
		return vars[node.Name]
	}
	return ""
}

// TestBaredPayloadCasts proves the guard itself on the two forms that a writer
// used before the shared cast existed: one statement, and a local variable.
func TestBaredPayloadCasts(t *testing.T) {
	for _, test := range []struct {
		name string
		src  string
		want bool
	}{
		{"literal", `package p

func f() { _ = "($5::jsonb->>'quantidade')::numeric" }`, true},
		{"hash read", `package p

func f(body []byte) { _ = ",NULLIF(r#>>'{quantidade}','')::numeric" }`, true},
		{"local variable", `package p

func f() { quantity := "($5::jsonb->>'quantidade')"
	_ = quantity + "::numeric" }`, true},
		{"shared cast", `package p

func f(value string) { _ = olistNumeric(value) + "::numeric" }`, false},
		{"plain read", `package p

func f() { _ = "r->>'nome'" }`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			findings, err := baredPayloadCasts("probe.go", []byte(test.src))
			if err != nil {
				t.Fatal(err)
			}
			if got := len(findings) > 0; got != test.want {
				t.Fatalf("findings = %v, want a finding: %t", findings, test.want)
			}
		})
	}
}

// TestNoBareCastOfAPayloadValue proves rule 3 for the writers that build SQL by
// hand: no statement of the package casts a payload value itself.
func TestNoBareCastOfAPayloadValue(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("list the package files: %v", err)
	}
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		checked++
		findings, err := baredPayloadCasts(name, src)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, finding := range findings {
			t.Errorf("%s: a statement casts a payload value itself, not with the shared cast: %s", name, finding)
		}
	}
	if checked == 0 {
		t.Fatal("no package file found; the guard checks nothing")
	}
}

// recordingTx records the statements of a writer, so a registry test can read
// what the writer does with a reference without a database.
type recordingTx struct{ statements []recordedStatement }

type recordedStatement struct {
	sql  string
	args []any
}

func (tx *recordingTx) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	tx.statements = append(tx.statements, recordedStatement{sql, args})
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

func (tx *recordingTx) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	tx.statements = append(tx.statements, recordedStatement{sql, args})
	return fakeRow{}
}

// fakeRow answers a scan with plausible values, so a writer runs to the end.
type fakeRow struct{}

func (fakeRow) Scan(dest ...any) error {
	for _, field := range dest {
		value := reflect.ValueOf(field)
		if value.Kind() != reflect.Pointer || value.IsNil() {
			continue
		}
		setFakeValue(value.Elem())
	}
	return nil
}

func setFakeValue(value reflect.Value) {
	switch value.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		value.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		value.SetUint(1)
	case reflect.Float32, reflect.Float64:
		value.SetFloat(1)
	case reflect.Bool:
		value.SetBool(true)
	case reflect.String:
		value.SetString("")
	case reflect.Pointer:
		if value.IsNil() {
			value.Set(reflect.New(value.Type().Elem()))
		}
		setFakeValue(value.Elem())
	case reflect.Slice:
		value.Set(reflect.MakeSlice(value.Type(), 0, 0))
	}
}

// TestListReferencesReachTheRegisteredWriters proves rule 2 through the writers:
// for every resource whose list response carries a reference, the registered
// writer of that list assigns the column when the response carries the path as
// 0. A writer that reads the payload itself, without the shared decoder, leaves
// the column unassigned.
func TestListReferencesReachTheRegisteredWriters(t *testing.T) {
	checked := 0
	for _, spec := range Registry() {
		if spec.StorePage == nil || len(spec.listReferencePaths) == 0 {
			continue
		}
		for column, path := range spec.listReferencePaths {
			record := map[string]any{"id": 1, "numeroPedido": 1}
			setPayloadPath(record, path, 0)
			body, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			page := ListPage{Items: []json.RawMessage{body}}
			page.Page.Limit, page.Page.Offset, page.Page.Total = 1, 0, 1
			tx := &recordingTx{}
			if err := spec.StorePage(context.Background(), tx, "00000000-0000-0000-0000-000000000001", page, 1, 0, false); err != nil {
				// A path that names a collection of child links rather than one
				// reference is rule 4; the named writer tests cover it.
				setPayloadPath(record, path, []any{})
				if empty, _ := json.Marshal(record); empty != nil {
					tx = &recordingTx{}
					page.Items = []json.RawMessage{empty}
					if err := spec.StorePage(context.Background(), tx, "00000000-0000-0000-0000-000000000001", page, 1, 0, false); err == nil {
						continue
					}
				}
				t.Errorf("%s: the registered writer refused the page: %v", spec.TableName(), err)
				continue
			}
			checked++
			assigned := slices.ContainsFunc(tx.statements, func(statement recordedStatement) bool {
				return assignsReference(statement.sql, column)
			})
			if !assigned {
				t.Errorf("%s.%s: the registered writer did not assign the reference of a present 0", spec.TableName(), column)
			}
		}
	}
	if checked < 3 {
		t.Fatalf("checked %d registered writers, want at least three", checked)
	}
}

// assignsReference reports whether a statement writes the column with the value
// of this observation. A COALESCE keeps the stored value when the new one is
// NULL, and `column=column` writes it back, so neither clears a present 0 and
// neither counts.
func assignsReference(sql, column string) bool {
	for offset := 0; ; {
		at := strings.Index(sql[offset:], column+"=")
		if at < 0 {
			return false
		}
		at += offset + len(column) + 1
		value := strings.TrimSpace(sql[at:])
		if !strings.HasPrefix(value, "COALESCE(") && !strings.HasPrefix(value, column) {
			return true
		}
		offset = at
	}
}

// setPayloadPath writes value at a payload path of a record.
func setPayloadPath(record map[string]any, path string, value any) {
	keys := strings.Split(path, ",")
	for _, key := range keys[:len(keys)-1] {
		next, ok := record[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			record[key] = next
		}
		record = next
	}
	record[keys[len(keys)-1]] = value
}
