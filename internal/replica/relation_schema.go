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
// Table and column names are unqualified. The target key is always id.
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
		name := fmt.Sprintf("replica.%s.%s -> replica.%s.id", relation.SourceTable, relation.SourceColumn, relation.TargetTable)
		if len(relation.TargetFields) == 0 {
			return relationFailure(name, telemetry.NewCause("no target fields declared"))
		}
		var foreignKey, index, trigger bool
		var wrongFields []string
		err := db.QueryRow(ctx, relationSchema, relation.SourceTable, relation.SourceColumn, relation.TargetTable, relation.TargetFields).
			Scan(&foreignKey, &index, &trigger, &wrongFields)
		if err != nil {
			return relationFailure(name, telemetry.WrapCause("inspect replica relation schema", err))
		}
		switch {
		case !foreignKey:
			return relationFailure(name, telemetry.NewCause("missing enforced foreign key"))
		case !index:
			return fmt.Errorf("check relation %s: %w on (account_id, %s)", name, telemetry.NewCause("missing index"), relation.SourceColumn)
		case !trigger:
			return relationFailure(name, telemetry.NewCause("missing enabled same-account trigger"))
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
// Trigger type 23 is ROW | BEFORE | INSERT | UPDATE. tgargs stores null-terminated names.
const relationSchema = `
WITH relation AS (
 SELECT child.oid AS source_table, parent.oid AS target_table,
  account.attnum AS account_column, source.attnum AS source_column, target.attnum AS target_column
 FROM pg_namespace ns
 JOIN pg_class child ON child.relnamespace = ns.oid AND child.relname = $1
 JOIN pg_class parent ON parent.relnamespace = ns.oid AND parent.relname = $3
 JOIN pg_attribute account ON account.attrelid = child.oid AND account.attname = 'account_id'
 JOIN pg_attribute source ON source.attrelid = child.oid AND source.attname = $2
 JOIN pg_attribute target ON target.attrelid = parent.oid AND target.attname = 'id'
 WHERE ns.nspname = 'replica' AND child.relkind = 'r' AND parent.relkind = 'r'
)
SELECT EXISTS (
 SELECT FROM relation r JOIN pg_constraint fk ON fk.conrelid = r.source_table AND fk.confrelid = r.target_table
 WHERE fk.contype = 'f' AND fk.convalidated AND fk.conenforced AND NOT fk.condeferrable
  AND fk.conkey = ARRAY[r.source_column] AND fk.confkey = ARRAY[r.target_column]
), EXISTS (
 SELECT FROM relation r JOIN pg_index idx ON idx.indrelid = r.source_table
 JOIN pg_class idx_class ON idx_class.oid = idx.indexrelid
 JOIN pg_am am ON am.oid = idx_class.relam
 JOIN pg_indexes visible ON visible.schemaname = 'replica' AND visible.tablename = $1 AND visible.indexname = idx_class.relname
 WHERE am.amname = 'btree' AND idx.indisvalid AND idx.indisready AND idx.indislive AND idx.indpred IS NULL
  AND idx.indnkeyatts >= 2 AND idx.indkey[0] = r.account_column AND idx.indkey[1] = r.source_column
), EXISTS (
 SELECT FROM relation r JOIN pg_trigger t ON t.tgrelid = r.source_table
 WHERE t.tgfoid = to_regprocedure('replica.check_same_account()') AND NOT t.tgisinternal
  AND t.tgenabled IN ('O', 'A') AND t.tgtype = 23 AND t.tgattr = ''::int2vector AND t.tgqual IS NULL
  AND t.tgnargs = 2 AND t.tgargs = convert_to($2, current_setting('server_encoding')) || '\x00'::bytea
   || convert_to($3, current_setting('server_encoding')) || '\x00'::bytea
), ARRAY(
 SELECT field.key FROM jsonb_each_text($4::jsonb) field
 WHERE NOT EXISTS (
  SELECT FROM relation r JOIN pg_attribute a ON a.attrelid = r.target_table AND a.attname = field.key
  WHERE a.attnum > 0 AND NOT a.attisdropped AND a.attname <> 'raw' AND format_type(a.atttypid, NULL) = field.value
 ) ORDER BY field.key
)`
