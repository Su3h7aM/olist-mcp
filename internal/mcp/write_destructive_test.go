package mcp

import (
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"testing"
)

func TestDestructiveOperations(t *testing.T) {
	rows, err := parseDestructiveOperations(destructiveTSV)
	if err != nil {
		t.Fatal(err)
	}
	var writes []catalog.Operation
	for _, op := range catalog.Operations() {
		if op.MirrorWrite() {
			writes = append(writes, op)
			if _, ok := rows[op.ID]; !ok {
				t.Fatalf("missing %s", op.ID)
			}
			delete(rows, op.ID)
		}
	}
	if len(writes) != 143 || len(rows) != 0 {
		t.Fatalf("writes=%d unknown=%v", len(writes), rows)
	}
	for _, id := range []string{"BaixarContaPagarAction", "BaixarContaReceberAction", "VincularContaMovimentacaoExtratoBancarioAction"} {
		if !destructiveOperations[id] {
			t.Errorf("%s must be destructive", id)
		}
	}
	var additive, destructive catalog.Operation
	for _, op := range writes {
		if destructiveOperations[op.ID] {
			destructive = op
		} else {
			additive = op
		}
	}
	if destructiveHint(nil) || destructiveHint([]catalog.Operation{additive}) || !destructiveHint([]catalog.Operation{additive, destructive}) {
		t.Fatal("incorrect aggregated hint")
	}
	for _, table := range []string{"", "x\tmaybe\treason", "x\ttrue\t", "x\ttrue\treason\nx\tfalse\treason", "x\ttrue\treason\textra"} {
		if _, err := parseDestructiveOperations(table); err == nil {
			t.Errorf("accepted malformed table %q", table)
		}
	}
}
