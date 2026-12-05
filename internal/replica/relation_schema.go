package replica

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// Relation identifies a foreign key between replica tables and the fields
// exposed from the target. TargetFields maps column names to PostgreSQL types
// as returned by format_type without type modifiers, such as bigint or numeric.
// Table and column names are unqualified. The target key is (account_id, id).
type Relation struct {
	SourceTable  string
	SourceColumn string
	TargetTable  string
	TargetFields map[string]string
}

// CheckRelations verifies the schema required by the supplied query relations.
func CheckRelations(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, relations []Relation) error {
	for _, relation := range relations {
		name := fmt.Sprintf("replica.%s(account_id, %s) -> replica.%s(account_id, id)", relation.SourceTable, relation.SourceColumn, relation.TargetTable)
		if len(relation.TargetFields) == 0 {
			return relationFailure(name, telemetry.NewCause("no target fields declared"))
		}
		var foreignKey, index bool
		var wrongFields []string
		err := db.QueryRow(ctx, relationSchema, relation.SourceTable, relation.SourceColumn, relation.TargetTable, relation.TargetFields).
			Scan(&foreignKey, &index, &wrongFields)
		if err != nil {
			return relationFailure(name, telemetry.WrapCause("inspect replica relation schema", err))
		}
		switch {
		case !foreignKey:
			return relationFailure(name, telemetry.NewCause("missing enforced composite foreign key"))
		case !index:
			return fmt.Errorf("check relation %s: %w on (account_id, %s)", name, telemetry.NewCause("missing index"), relation.SourceColumn)
		case len(wrongFields) != 0:
			return fmt.Errorf("check relation %s: %w %v", name, telemetry.NewCause("missing or incorrect typed target columns"), wrongFields)
		}
	}
	return nil
}

// The returned text identifies the relation for startup checks. The declared
// cause gives telemetry the fixed description.
func relationFailure(name string, err error) error {
	return fmt.Errorf("check relation %s: %w", name, err)
}

// pg_index exposes the ordered key column numbers without parsing pg_indexes.indexdef.
const relationSchema = `
WITH relation AS (
 SELECT child.oid AS source_table, parent.oid AS target_table,
  child_account.attnum AS source_account, source.attnum AS source_column,
  parent_account.attnum AS target_account, target.attnum AS target_column
 FROM pg_namespace ns
 JOIN pg_class child ON child.relnamespace = ns.oid AND child.relname = $1
 JOIN pg_class parent ON parent.relnamespace = ns.oid AND parent.relname = $3
 JOIN pg_attribute child_account ON child_account.attrelid = child.oid AND child_account.attname = 'account_id' AND child_account.attnotnull
 JOIN pg_attribute parent_account ON parent_account.attrelid = parent.oid AND parent_account.attname = 'account_id' AND parent_account.attnotnull
 JOIN pg_attribute source ON source.attrelid = child.oid AND source.attname = $2
 JOIN pg_attribute target ON target.attrelid = parent.oid AND target.attname = 'id'
 WHERE ns.nspname = 'replica' AND child.relkind = 'r' AND parent.relkind = 'r'
)
SELECT EXISTS (
 SELECT FROM relation r JOIN pg_constraint fk ON fk.conrelid = r.source_table AND fk.confrelid = r.target_table
 WHERE fk.contype = 'f' AND fk.convalidated AND fk.conenforced AND NOT fk.condeferrable
  AND fk.confmatchtype = 's'
  AND fk.conkey = ARRAY[r.source_account, r.source_column] AND fk.confkey = ARRAY[r.target_account, r.target_column]
  AND NOT EXISTS (SELECT FROM pg_trigger t WHERE t.tgconstraint = fk.oid AND t.tgenabled NOT IN ('O', 'A'))
), EXISTS (
 SELECT FROM relation r JOIN pg_index idx ON idx.indrelid = r.source_table
 JOIN pg_class idx_class ON idx_class.oid = idx.indexrelid
 JOIN pg_am am ON am.oid = idx_class.relam
 JOIN pg_indexes visible ON visible.schemaname = 'replica' AND visible.tablename = $1 AND visible.indexname = idx_class.relname
 WHERE am.amname = 'btree' AND idx.indisvalid AND idx.indisready AND idx.indislive AND idx.indpred IS NULL
  AND idx.indnkeyatts >= 2 AND idx.indkey[0] = r.source_account AND idx.indkey[1] = r.source_column
), ARRAY(
 SELECT field.key FROM jsonb_each_text($4::jsonb) field
 WHERE NOT EXISTS (
  SELECT FROM relation r JOIN pg_attribute a ON a.attrelid = r.target_table AND a.attname = field.key
  WHERE a.attnum > 0 AND NOT a.attisdropped AND a.attname <> 'raw' AND format_type(a.atttypid, NULL) = field.value
 ) ORDER BY field.key
)`
