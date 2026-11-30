package replica

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// FieldObservation describes where a registered projection gets its value.
type FieldObservation struct {
	List, Detail bool
	// Money marks a numeric field that carries money in the contract.
	Money       bool
	Description string
}

// FieldObservations returns a copy of the observation metadata for typed fields.
func (r ResourceSpec) FieldObservations() map[string]FieldObservation {
	fields := make(map[string]FieldObservation, len(r.typedFields))
	for _, field := range r.typedFields {
		fields[field.column] = FieldObservation{
			List: !field.detailOnly, Detail: !field.listOnly, Money: field.money, Description: field.readDescription,
		}
	}
	return fields
}

// ListWritesReference reports whether a resource's list store writes the key.
// The registry supplies the upstream property that establishes each key.
func (r ResourceSpec) ListWritesReference(column string) bool {
	return r.ListOperation != "" && r.listReferencePaths[column] != ""
}

// ReadColumn is a column that the replica reader can select. Index names an
// unconditional btree with account_id followed by this column, when one exists.
type ReadColumn struct {
	Name, Type, Index string
}

// ReadColumns returns the columns of the registered tables at startup.
func ReadColumns(ctx context.Context, db *pgxpool.Pool, specs []ResourceSpec) (map[string][]ReadColumn, error) {
	tables := make([]string, len(specs))
	for i, spec := range specs {
		tables[i] = spec.TableName()
	}
	rows, err := db.Query(ctx, `
SELECT c.relname, a.attname, format_type(a.atttypid,NULL), COALESCE((
 SELECT x.relname FROM pg_index i JOIN pg_class x ON x.oid=i.indexrelid JOIN pg_am am ON am.oid=x.relam
 WHERE i.indrelid=c.oid AND i.indisvalid AND i.indisready AND i.indislive
 AND am.amname='btree' AND i.indpred IS NULL AND i.indnkeyatts>=2
 AND i.indkey[0]=account.attnum AND i.indkey[1]=a.attnum
 ORDER BY x.relname LIMIT 1
),'')
FROM pg_class c
JOIN pg_namespace n ON n.oid=c.relnamespace
JOIN pg_attribute a ON a.attrelid=c.oid
JOIN pg_attribute account ON account.attrelid=c.oid AND account.attname='account_id'
WHERE n.nspname='replica' AND c.relname=ANY($1) AND c.relkind='r'
 AND a.attnum>0 AND NOT a.attisdropped
 AND has_column_privilege('gateway_replica_reader',c.oid,a.attnum,'SELECT')
ORDER BY c.relname,a.attnum`, tables)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := make(map[string][]ReadColumn, len(tables))
	for rows.Next() {
		var table string
		var column ReadColumn
		if err := rows.Scan(&table, &column.Name, &column.Type, &column.Index); err != nil {
			return nil, err
		}
		columns[table] = append(columns[table], column)
	}
	return columns, rows.Err()
}

// ReadCollectionCheck describes an extent filled by a separate child request.
// The check column belongs to the parent, so an empty list still has a proof. A
// collection with its own observation (D0079) proves it with that observation.
func (r ResourceSpec) ReadCollectionCheck() (column, operation string) {
	switch r.Name {
	case ReceivableReceipts.Name, PayableReceipts.Name:
		return "receipts_checked_at", r.Detail.Operation
	default:
		return "", ""
	}
}

// IsReadDataColumn excludes replica bookkeeping and surrogate keys. Declared
// foreign keys enter the public model as relations to account-local Olist IDs.
func (r ResourceSpec) IsReadDataColumn(name string) bool {
	switch name {
	case "id", "account_id", "ordinal", "raw", "list_item", "detail", "detail_loaded", "detail_pending", "synced_at", "olist_updated_at", CategoryTreePath, "deleted_at", "missed_scans", "list_position", "revision":
		return false
	}
	if strings.HasSuffix(name, "_revision") || strings.HasSuffix(name, "_checked_at") {
		return false
	}
	for _, relation := range r.Relations {
		if relation.Column == name {
			return false
		}
	}
	return true
}
