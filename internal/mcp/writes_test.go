package mcp

import (
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

func TestWriteToolsCoverMirrorOperations(t *testing.T) {
	covered := make(map[string]bool)
	names := make(map[string]bool)
	for _, tool := range writeTools {
		op, ok := catalog.ByID(tool.operation)
		if !ok || !op.MirrorWrite() || len(op.PathParams) > 1 || len(op.Query) != 0 {
			t.Fatalf("%s has an unsupported request shape", tool.name)
		}
		if covered[tool.operation] || names[tool.name] {
			t.Fatalf("duplicate tool or operation: %s %s", tool.name, tool.operation)
		}
		covered[tool.operation] = true
		names[tool.name] = true
	}
	for _, op := range catalog.Operations() {
		if op.MirrorWrite() && !covered[op.ID] {
			t.Errorf("mirror operation %s has no MCP write tool", op.ID)
		}
	}
}
