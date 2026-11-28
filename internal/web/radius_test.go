package web

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
)

// One radius logic: the theme derives each step from --radius, and a part takes
// a step. A radius written as a value in a template would not follow it.
func TestRadiusComesFromTheTheme(t *testing.T) {
	css, err := os.ReadFile("styles/theme.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"sm", "md", "lg", "xl"} {
		if !regexp.MustCompile(`--radius-` + step + `: (calc\()?var\(--radius\)`).Match(css) {
			t.Errorf("--radius-%s does not derive from --radius", step)
		}
	}
	class := regexp.MustCompile(`\brounded-[-a-z0-9.\[\]()]+`)
	step := regexp.MustCompile(`^rounded(-(t|r|b|l|tl|tr|bl|br))?-(sm|md|lg|xl|full)$`)
	err = fs.WalkDir(os.DirFS("."), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.HasSuffix(path, "_templ.go") || strings.HasSuffix(path, "_test.go") ||
			!strings.HasSuffix(path, ".templ") && !strings.HasSuffix(path, ".go") {
			return err
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, use := range class.FindAllString(string(source), -1) {
			if !step.MatchString(use) {
				t.Errorf("%s: %q is not a radius step", path, use)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
