package replica

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The four decoder rules of 0109 hold for one resource because its decoder uses
// a shared helper, not because someone fixed that resource. These tests derive
// their cases from the registry, so a resource that joins the registry is
// covered without a new test (0109 rule 5).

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
