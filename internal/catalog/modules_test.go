package catalog

import (
	"testing"
)

func TestModuleCoverage(t *testing.T) {
	for _, op := range Operations() {
		if !op.Scope().Supported() {
			t.Errorf("%s (%s %s, tag %q) has no supported module capability", op.ID, op.Method, op.Path, op.Tag)
		}
	}
}
