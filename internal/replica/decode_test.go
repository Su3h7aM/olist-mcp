package replica

import (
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

// A writer that builds SQL by hand must read a payload value with the shared cast
// of fields.go, or one resource misses the Olist number and date forms (0109).
var (
	payloadCast = regexp.MustCompile(`::(numeric|date|timestamp|timestamptz)`)
	// expressionBoundary starts another expression, which a cast never crosses.
	expressionBoundary = regexp.MustCompile(`(?i) (and|or|not|then|else|when|is|set|where|select) `)
)

// baredPayloadCast reports whether a SQL text casts a payload read (#>> or ->>)
// itself. A cast of a parameter, such as $5::timestamptz, is not a payload cast.
func baredPayloadCast(text string) bool {
	for _, cast := range payloadCast.FindAllStringIndex(text, -1) {
		before := text[:cast[0]]
		read := max(strings.LastIndex(before, "->>"), strings.LastIndex(before, "#>>"))
		if read >= 0 && !expressionBoundary.MatchString(before[read:]) {
			return true
		}
	}
	return false
}

// baredPayloadCasts returns the places of a source with such a cast. It joins the
// parts of a string expression and resolves local string variables first.
func baredPayloadCasts(name string, src []byte) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		return nil, err
	}
	var findings []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok {
			continue
		}
		vars := make(map[string]string)
		ast.Inspect(function, func(node ast.Node) bool {
			if assignment, ok := node.(*ast.AssignStmt); ok && len(assignment.Lhs) == 1 && len(assignment.Rhs) == 1 {
				if variable, ok := assignment.Lhs[0].(*ast.Ident); ok {
					if text := joinedText(assignment.Rhs[0], vars); text != "" {
						vars[variable.Name] = text
					}
				}
			}
			return true
		})
		ast.Inspect(function, func(node ast.Node) bool {
			expression, ok := node.(ast.Expr)
			if !ok {
				return true
			}
			binary, joined := expression.(*ast.BinaryExpr)
			joined = joined && binary.Op == token.ADD
			if _, literal := expression.(*ast.BasicLit); !literal && !joined {
				return true
			}
			if text := joinedText(expression, vars); baredPayloadCast(text) {
				findings = append(findings, fset.Position(expression.Pos()).String()+": "+strings.Join(strings.Fields(text), " "))
			}
			return false
		})
	}
	return findings, nil
}

// joinedText returns the literal text of a string expression. A call is a
// computed value, so a call to the shared cast has no text.
func joinedText(expression ast.Expr, vars map[string]string) string {
	switch node := expression.(type) {
	case *ast.BasicLit:
		if text, err := strconv.Unquote(node.Value); node.Kind == token.STRING && err == nil {
			return text
		}
	case *ast.BinaryExpr:
		if node.Op == token.ADD {
			return joinedText(node.X, vars) + joinedText(node.Y, vars)
		}
	case *ast.ParenExpr:
		return joinedText(node.X, vars)
	case *ast.Ident:
		return vars[node.Name]
	}
	return ""
}

// TestBaredPayloadCasts proves the guard on the forms that writers used.
func TestBaredPayloadCasts(t *testing.T) {
	for _, test := range []struct {
		name, body string
		want       bool
	}{
		{"literal", `func f() { _ = "($5::jsonb->>'quantidade')::numeric" }`, true},
		{"hash read", `func f() { _ = ",NULLIF(r#>>'{quantidade}','')::numeric" }`, true},
		{"local variable", "func f() { quantity := \"($5::jsonb->>'quantidade')\"\n_ = quantity + \"::numeric\" }", true},
		{"shared cast", `func f(value string) { _ = olistNumeric(value) + "::numeric" }`, false},
		{"plain read", `func f() { _ = "r->>'nome'" }`, false},
	} {
		findings, err := baredPayloadCasts("probe.go", []byte("package p\n\n"+test.body))
		if err != nil || len(findings) > 0 != test.want {
			t.Errorf("%s: findings = %v, %v, want a finding: %t", test.name, findings, err, test.want)
		}
	}
}

// TestNoBareCastOfAPayloadValue applies the guard to every file of the package.
func TestNoBareCastOfAPayloadValue(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		findings, err := baredPayloadCasts(name, src)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, finding := range findings {
			t.Errorf("a statement casts a payload value itself, not with the shared cast: %s", finding)
		}
	}
	if checked == 0 {
		t.Fatal("no package file found; the guard checks nothing")
	}
}
