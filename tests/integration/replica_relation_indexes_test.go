//go:build integration

package integration

import (
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestReplicaRelationIndexes(t *testing.T) {
	e := newEnv(t, nil)
	specs := replica.Registry()
	columns, err := replica.ReadColumns(t.Context(), e.pool, specs)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range specs {
		observations := spec.FieldObservations()
		for _, column := range columns[spec.TableName()] {
			if column.Type == "numeric" && spec.IsReadDataColumn(column.Name) {
				if _, ok := observations[column.Name]; !ok {
					t.Errorf("%s.%s has no registered numeric field", spec.TableName(), column.Name)
				}
			}
		}
		for _, ref := range spec.Relations {
			table := spec.TableName()
			i := slices.IndexFunc(columns[table], func(col replica.ReadColumn) bool { return col.Name == ref.Column })
			if i < 0 || columns[table][i].Index == "" {
				t.Errorf("%s.%s -> %s has no readable indexed link", table, ref.Column, ref.Target.TableName())
				continue
			}
			t.Logf("%s.%s -> %s uses %s", table, ref.Column, ref.Target.TableName(), columns[table][i].Index)
		}
	}
}
