package sync

import (
	"encoding/csv"
	"net/http"
	"os"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestCatalogParity(t *testing.T) {
	registered := make(map[string]string)
	for _, spec := range replica.Registry() {
		for _, id := range append([]string{spec.ListOperation, spec.Detail.Operation, spec.MarkerOperation,
			spec.AlternateListOperation, spec.AlternateDetailOperation}, spec.ChildOperations...) {
			if id == "" {
				continue
			}
			if previous, exists := registered[id]; exists {
				t.Errorf("%s is registered for both %s and %s", id, previous, spec.TableName())
			}
			registered[id] = spec.TableName()
			if op, ok := catalog.ByID(id); !ok || op.Method != http.MethodGet {
				t.Errorf("%s registers %s, which is not a catalog GET", spec.TableName(), id)
			}
		}
	}
	exclusions := readParityExclusions(t)
	var covered, pending, excluded int
	for _, op := range catalog.Operations() {
		if op.Method != http.MethodGet {
			continue
		}
		_, inRegistry := registered[op.ID]
		entry, inExclusions := exclusions[op.ID]
		switch {
		case inRegistry && inExclusions:
			t.Errorf("GET %s (%s) is registered and also in parity_exclusions.tsv", op.Path, op.ID)
		case !inRegistry && !inExclusions:
			t.Errorf("unclassified GET %s (%s)", op.Path, op.ID)
		case inRegistry:
			covered++
		case entry.status == "pending":
			pending++
			t.Logf("pending GET %s (%s): %s", op.Path, op.ID, entry.reason)
		default:
			excluded++
		}
		delete(exclusions, op.ID)
	}
	for id := range exclusions {
		t.Errorf("exclusion %s is not a catalog GET", id)
	}
	t.Logf("catalog GET operations: %d registered, %d pending, %d excluded", covered, pending, excluded)
}

type parityExclusion struct {
	status, reason string
}

func readParityExclusions(t *testing.T) map[string]parityExclusion {
	t.Helper()
	file, err := os.Open("testdata/parity_exclusions.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader := csv.NewReader(file)
	reader.Comma, reader.Comment, reader.FieldsPerRecord = '\t', '#', 3
	rows, err := reader.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	exclusions := make(map[string]parityExclusion, len(rows))
	for _, row := range rows {
		id, status, reason := row[0], row[1], row[2]
		if _, exists := exclusions[id]; exists {
			t.Errorf("duplicate exclusion for %s", id)
		}
		switch status {
		case "pending":
			if reason != "parity backlog" {
				t.Errorf("pending exclusion for %s has reason %q", id, reason)
			}
		case "excluded":
			if reason == "" || reason == "parity backlog" {
				t.Errorf("exclusion for %s needs a specific reason", id)
			}
		default:
			t.Errorf("exclusion for %s has unknown status %q", id, status)
		}
		exclusions[id] = parityExclusion{status, reason}
	}
	return exclusions
}
