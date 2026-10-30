package replicaread

import (
	"context"
	"database/sql"
	"fmt"
)

// queryOneRow returns the first row of query as a column map, or false when
// the query matches nothing. Every query filters by account_id.
func queryOneRow(ctx context.Context, database *sql.DB, query string, args ...any) (map[string]any, bool, error) {
	rows, err := database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, fmt.Errorf("replicaread: query row: %w", err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, false, fmt.Errorf("replicaread: read columns: %w", err)
	}
	if !rows.Next() {
		if err := rows.Close(); err != nil {
			return nil, false, fmt.Errorf("replicaread: read row: %w", err)
		}
		return nil, false, nil
	}
	record, err := scanRecord(rows, columns)
	if err != nil {
		return nil, false, err
	}
	if err := rows.Close(); err != nil {
		return nil, false, fmt.Errorf("replicaread: read row: %w", err)
	}
	return record, true, nil
}

// queryChildRows returns every row of a child query in its ORDER BY order.
func queryChildRows(ctx context.Context, database *sql.DB, query string, args ...any) ([]map[string]any, error) {
	rows, err := database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("replicaread: query children: %w", err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("replicaread: read columns: %w", err)
	}
	var out []map[string]any
	for rows.Next() {
		record, err := scanRecord(rows, columns)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("replicaread: read children: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("replicaread: read children: %w", err)
	}
	return out, nil
}

// intColumn reads an INTEGER column as int64.
func intColumn(record map[string]any, column string) (int64, bool) {
	value, ok := record[column]
	if !ok || value == nil {
		return 0, false
	}
	switch amount := value.(type) {
	case int64:
		return amount, true
	case float64:
		return int64(amount), true
	default:
		return 0, false
	}
}

// floatColumn reads a REAL (or INTEGER) column as float64.
func floatColumn(record map[string]any, column string) (float64, bool) {
	value, ok := record[column]
	if !ok || value == nil {
		return 0, false
	}
	switch amount := value.(type) {
	case float64:
		return amount, true
	case int64:
		return float64(amount), true
	default:
		return 0, false
	}
}

// putText copies a TEXT column under key when non-NULL.
func putText(out, record map[string]any, column, key string) {
	if value, ok := record[column]; ok && value != nil {
		if text, ok := stringValue(value); ok {
			out[key] = text
		}
	}
}

// putInt copies an INTEGER column under key when non-NULL.
func putInt(out, record map[string]any, column, key string) {
	if amount, ok := intColumn(record, column); ok {
		out[key] = amount
	}
}

// putFloat copies a REAL column under key when non-NULL.
func putFloat(out, record map[string]any, column, key string) {
	if amount, ok := floatColumn(record, column); ok {
		out[key] = amount
	}
}

// putMoney copies an integer-cents column as reais under key when non-NULL.
func putMoney(out, record map[string]any, column, key string) {
	if amount, ok := intColumn(record, column); ok {
		out[key] = float64(amount) / 100
	}
}

// putFlag copies a 0/1 column as a JSON boolean under key when non-NULL.
func putFlag(out, record map[string]any, column, key string) {
	if amount, ok := intColumn(record, column); ok {
		out[key] = amount == 1
	}
}

// putRef copies an id column as a nested {"id"} object when non-NULL.
func putRef(out, record map[string]any, column, key string) {
	if amount, ok := intColumn(record, column); ok {
		out[key] = map[string]any{"id": amount}
	}
}
