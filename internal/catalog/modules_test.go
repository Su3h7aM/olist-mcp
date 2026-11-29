package catalog

import "testing"

func TestModuleCoverage(t *testing.T) {
	for _, op := range Operations() {
		if op.Scope() == (Scope{}) {
			t.Errorf("%s (%s %s, tag %q) has no module capability", op.ID, op.Method, op.Path, op.Tag)
		}
	}
}
