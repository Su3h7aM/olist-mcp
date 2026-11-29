package web

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/web/components"
)

func assertDashboardTime(t *testing.T, body string, at time.Time, dateOnly, relative bool) {
	t.Helper()
	at = at.UTC()
	title := at.Format("02 Jan 2006 15:04:05 UTC")
	fallback := title
	if dateOnly {
		fallback = at.Format("02 Jan 2006 UTC")
	}
	mustContain(t, "local time", body,
		`datetime="`+at.Format(time.RFC3339)+`"`,
		`title="`+title+`"`,
		`data-init="`,
		`data-on:times-refresh="`,
		`Intl.DateTimeFormat(undefined, {dateStyle, timeStyle, hourCycle: &#39;h23&#39;})`,
		`data-relative="`+strconv.FormatBool(relative)+`"`,
		`data-date-only="`+strconv.FormatBool(dateOnly)+`"`,
	)
	if !relative {
		mustContain(t, "UTC fallback", body, ">"+fallback+"</time>")
	}
}

func TestTimeComponentNormalizesToUTC(t *testing.T) {
	at := time.Date(2026, 11, 20, 10, 0, 7, 0, time.FixedZone("UTC+3", 3*60*60))
	var body strings.Builder
	if err := components.Time(components.TimeArgs{At: at}).Render(t.Context(), &body); err != nil {
		t.Fatal(err)
	}
	assertDashboardTime(t, body.String(), at, false, false)
}

func TestDashboardRelativeTimesKeepTheirText(t *testing.T) {
	at := time.Now().Add(-2 * time.Hour).UTC()
	account := summary("north", "North Store", accounts.StatusActive)
	account.Authorized, account.HasTokens = true, true
	account.AccessExpiry, account.RefreshExpiry = &at, &at
	handler, _, session, _ := accountsHandler(t, account)
	for name, body := range map[string]string{
		"list":   sendForm(handler, "GET", "/operator/", nil, session).Body.String(),
		"detail": openRow(t, handler, "/accounts/north", session),
	} {
		t.Run(name, func(t *testing.T) {
			assertDashboardTime(t, body, at, false, true)
			mustContain(t, "relative time", body, ">expired 2 h ago</time>")
		})
	}
}

func TestDashboardAbsoluteTimesUseLocalTimeComponent(t *testing.T) {
	f := newActivityFixture(t)
	entry := logEntry(7, "/v1/contas-receber", 200)
	entry.OccurredAt = time.Date(2026, 11, 20, 10, 0, 7, 0, time.UTC)
	f.activity.add(entry)
	body := f.get("/log", http.StatusOK)
	assertDashboardTime(t, body, entry.OccurredAt, false, false)
	mustContain(t, "time patch refresh", body,
		`t === &#39;datastar-patch-elements&#39;`,
		`document.querySelectorAll(&#39;time&#39;)`,
		`new Event(&#39;times-refresh&#39;)`,
	)
	assertDashboardTime(t, openRow(t, f.handler, "/log/7?account=north", f.session), entry.OccurredAt, false, false)
}

// The shared component owns every time element and display layout. DateOnly
// remains only for the UTC calendar metadata of DateTimeInput.
func TestDashboardTimesUseOneComponent(t *testing.T) {
	formatCall := regexp.MustCompile(`\.Format\(([^)]*)\)`)
	timeElement := regexp.MustCompile(`<time(?:\s|>)`)
	err := fs.WalkDir(os.DirFS("."), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.HasSuffix(path, "_templ.go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		if !strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".templ") {
			return nil
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if path != "components/time.templ" && timeElement.Match(source) {
			t.Errorf("%s has a time element outside components.Time", path)
		}
		if strings.HasSuffix(path, ".go") {
			if path == "components/time.go" {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, source, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				selector, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || selector.Sel.Name != "Format" {
					return true
				}
				if path == "components/date_time.go" && len(call.Args) == 1 && isDateOnly(call.Args[0]) {
					return true
				}
				t.Errorf("%s: time display uses Format outside components.Time", path)
				return true
			})
			return nil
		}
		if path == "components/time.templ" {
			return nil
		}
		for _, match := range formatCall.FindAllStringSubmatch(string(source), -1) {
			if path != "components/date_time.templ" || strings.TrimSpace(match[1]) != "time.DateOnly" {
				t.Errorf("%s: time display uses Format outside components.Time", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func isDateOnly(expression ast.Expr) bool {
	selector, ok := expression.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "DateOnly" {
		return false
	}
	packageName, ok := selector.X.(*ast.Ident)
	return ok && packageName.Name == "time"
}
