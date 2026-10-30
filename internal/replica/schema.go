package replica

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"strings"
	"time"

	_ "time/tzdata"
)

// Schema is the replica DDL. go:embed patterns cannot leave the module tree
// (and ../ is rejected), and migrations/embed.go is owned by another task,
// so this package carries a copy at 003_replica.sql. The copy must stay
// byte-identical to migrations/003_replica.sql; TestEmbeddedSchemaMatches
// Migration enforces that.
//
//go:embed 003_replica.sql
var Schema string

// TableNames lists every table Schema creates, in dependency order. Apply
// refuses to run when any of them already exists; the test asserts that the
// database holds exactly these tables after Apply.
func TableNames() []string {
	return []string{
		"accounts",
		"contact_types",
		"users",
		"deposits",
		"payment_methods",
		"receipt_methods",
		"receipt_means",
		"receipt_mean_forms",
		"payment_means",
		"shipping_gateways",
		"shipping_methods",
		"freight_methods",
		"operation_natures",
		"carriers",
		"intermediaries",
		"sales_channels",
		"categories",
		"revenue_expense_categories",
		"brands",
		"tag_groups",
		"tags",
		"bank_accounts",
		"financial_accounts",
		"sellers",
		"contacts",
		"contact_persons",
		"contact_type_links",
		"products",
		"product_seo_keywords",
		"product_cost_history",
		"product_suppliers",
		"product_variations",
		"variation_grades",
		"product_kit_items",
		"product_production_items",
		"product_production_steps",
		"product_attachments",
		"product_tags",
		"stock_balance",
		"price_lists",
		"price_list_exceptions",
		"services",
		"crm_stages",
		"quote_templates",
		"quote_template_items",
		"quote_template_payment_days",
		"quote_template_payment_notes",
		"quotes",
		"quote_items",
		"quote_payment_days",
		"quote_payment_notes",
		"quote_markers",
		"invoices",
		"invoice_items",
		"invoice_installments",
		"invoice_integrated_payments",
		"invoice_markers",
		"orders",
		"order_items",
		"order_installments",
		"order_integrated_payments",
		"order_markers",
		"separations",
		"separation_items",
		"shipment_groups",
		"shipment_items",
		"crm_cases",
		"crm_actions",
		"crm_notes",
		"crm_case_markers",
		"payables",
		"payable_receipts",
		"payable_markers",
		"receivables",
		"receivable_receipts",
		"receivable_markers",
		"cash_entries",
		"cash_attachments",
		"cash_markers",
		"bank_statements",
		"statement_movements",
		"accounting_accounts",
		"purchase_order",
		"purchase_order_item",
		"purchase_order_installment",
		"purchase_order_markers",
		"service_orders",
		"service_order_markers",
		"product_change_logs",
		"stock_movement",
		"account_info",
		"sync_progress",
		"sync_event",
	}
}

// Apply installs the replica schema in one transaction. It enables foreign
// key enforcement on the connection, refuses to run when the database
// already holds any replica table (so a half-applied schema is never
// silently extended), and otherwise executes Schema atomically.
func Apply(ctx context.Context, db *sql.DB) error {
	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("replica: ping: %w", err)
	}
	// PRAGMA foreign_keys is a no-op inside a transaction, so set it
	// outside the schema transaction; the migration also carries it.
	if _, err := db.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		return fmt.Errorf("replica: enable foreign keys: %w", err)
	}
	if err := checkSyncProgressColumns(ctx, db); err != nil {
		return err
	}
	names := TableNames()
	placeholders := make([]string, len(names))
	args := make([]any, len(names))
	for i, name := range names {
		placeholders[i] = "?"
		args[i] = name
	}
	query := "SELECT name FROM sqlite_master WHERE type = 'table' AND name IN (" +
		strings.Join(placeholders, ", ") + ")"
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("replica: inspect schema: %w", err)
	}
	var existing []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return fmt.Errorf("replica: inspect schema: %w", err)
		}
		existing = append(existing, name)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("replica: inspect schema: %w", err)
	}
	if len(existing) > 0 {
		return fmt.Errorf("replica: tables already exist: %s", strings.Join(existing, ", "))
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("replica: begin: %w", err)
	}
	if _, err := tx.ExecContext(ctx, Schema); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("replica: apply schema: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("replica: commit: %w", err)
	}
	return nil
}

// DefaultZoneName is the one zone constant every Olist timestamp is parsed
// through. UNVERIFIED: the Olist docs state no time zone for API dates (see
// the "Timezone" section in docs/replica-design.md). Values that carry
// their own offset ignore this constant; values without one are read as
// wall-clock time in this zone.
const DefaultZoneName = "America/Sao_Paulo"

// timestampLayouts are tried in order. Layouts with a zone offset win over
// the bare wall-clock layouts, so an explicit offset is never overridden by
// the default zone.
var timestampLayouts = []string{
	"2006-01-02",
	time.RFC3339Nano,
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05Z07:00",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
}

// ParseTimestamp parses one Olist timestamp and returns it for storage.
// A date-only value (Y-m-d) is returned unchanged as DATE text with no zone
// applied. Any other value is returned as RFC 3339 in America/Sao_Paulo: an explicit offset
// is honored, otherwise the wall-clock time is read in DefaultZoneName. An
// empty input returns an empty output; an unparseable input returns an
// error and must be stored as NULL and counted, never guessed.
func ParseTimestamp(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if len(value) == len("2006-01-02") {
		if _, err := time.Parse("2006-01-02", value); err == nil {
			return value, nil
		}
	}
	loc, err := time.LoadLocation(DefaultZoneName)
	if err != nil {
		return "", fmt.Errorf("replica: load zone %s: %w", DefaultZoneName, err)
	}
	var lastErr error
	for _, layout := range timestampLayouts[1:] {
		var t time.Time
		if layout == "2006-01-02T15:04:05" || layout == "2006-01-02 15:04:05" {
			t, lastErr = time.ParseInLocation(layout, value, loc)
		} else {
			t, lastErr = time.Parse(layout, value)
		}
		if lastErr == nil {
			return t.In(loc).Format(time.RFC3339), nil
		}
	}
	return "", fmt.Errorf("replica: unparseable timestamp %q", value)
}

// requiredSyncProgressColumns are the sync_progress columns the incremental
// sync needs. An older database cannot be upgraded in place (the project has
// no backward compatibility), so Apply names the problem and stops.
var requiredSyncProgressColumns = []string{"watermark", "pass_started_at", "full_completed", "pass_rejected"}

// checkSyncProgressColumns refuses a database whose sync_progress predates the
// incremental sync columns. A database without sync_progress is fresh and passes.
func checkSyncProgressColumns(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", "sync_progress")
	if err != nil {
		return fmt.Errorf("replica: inspect sync_progress: %w", err)
	}
	have := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return fmt.Errorf("replica: inspect sync_progress: %w", err)
		}
		have[name] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("replica: inspect sync_progress: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("replica: inspect sync_progress: %w", err)
	}
	if len(have) == 0 {
		return nil
	}
	var missing []string
	for _, column := range requiredSyncProgressColumns {
		if !have[column] {
			missing = append(missing, column)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("replica: sync_progress predates the incremental sync schema (missing %s); recreate the replica database", strings.Join(missing, ", "))
	}
	return nil
}
