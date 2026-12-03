package web

import (
	"os"
	"strings"
	"testing"
)

// Some classes live only in Go files. The stylesheet must scan them, or the
// elements that carry them look like any other.
func TestClassesOfGoFilesAreInTheStylesheet(t *testing.T) {
	css, err := os.ReadFile("assets/dashboard.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, class := range strings.Fields(idleChoice) {
		if selector := "." + strings.ReplaceAll(class, ":", `\:`); !strings.Contains(string(css), selector) {
			t.Errorf("the stylesheet has no rule for %s", class)
		}
	}
}
