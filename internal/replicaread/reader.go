package replicaread

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
)

// Reader serves read-only account-tool views over the relational replica.
// The zero value is not usable; build one with New.
type Reader struct {
	database *sql.DB
}

// New returns a Reader over database. It returns an error for a nil
// database. The caller owns the database lifetime.
func New(database *sql.DB) (*Reader, error) {
	if database == nil {
		return nil, fmt.Errorf("replicaread: nil database")
	}
	return &Reader{database: database}, nil
}

// Row is one replica record. RemoteID is the integer id rendered as a
// string, ObservedAt is the row's synced_at timestamp (RFC 3339), and
// Fields holds the column values for the requested view (see package doc).
type Row struct {
	RemoteID   string
	ObservedAt string
	Fields     map[string]any
}

// Page is one slice of rows in remote-id order. Items holds at most Limit
// rows, HasMore is exact (true only when rows remain past this page), and
// Limit and Offset echo the effective pagination.
type Page struct {
	Items   []Row
	HasMore bool
	Limit   int
	Offset  int
}

// Coverage is the sync state of one resource within one account. Status is
// "pending" when no progress row exists, otherwise the stored state;
// LastSuccessAt is empty when none is stored; Complete is true only when
// the stored state is "done".
type Coverage struct {
	Status        string
	LastSuccessAt string
	Complete      bool
}

// resourceConfig maps a public resource to its replica table and to the
// replicasync endpoint name keying sync_progress.
type resourceConfig struct {
	table    string
	endpoint string
}

// resolveResource maps a public resource name to its table and endpoint.
func resolveResource(resource string) (resourceConfig, error) {
	switch resource {
	case "products":
		return resourceConfig{table: "products", endpoint: "products"}, nil
	case "customers":
		return resourceConfig{table: "contacts", endpoint: "contacts"}, nil
	case "orders":
		return resourceConfig{table: "orders", endpoint: "orders"}, nil
	default:
		return resourceConfig{}, fmt.Errorf("replicaread: unknown resource %q", resource)
	}
}

// checkView rejects anything but the two supported views.
func checkView(view string) error {
	if view != "summary" && view != "full" {
		return fmt.Errorf("replicaread: unknown view %q", view)
	}
	return nil
}

// Page returns one page of rows for account and resource in remote-id
// order. Resource is one of products, customers or orders; view is summary
// or full. It returns an error for an unknown resource or view, an empty
// account, or a negative limit or offset.
func (reader *Reader) Page(ctx context.Context, account, resource, view string, limit, offset int) (Page, error) {
	config, err := resolveResource(resource)
	if err != nil {
		return Page{}, err
	}
	if err := checkView(view); err != nil {
		return Page{}, err
	}
	if account == "" {
		return Page{}, fmt.Errorf("replicaread: account is required")
	}
	if limit < 0 || offset < 0 {
		return Page{}, fmt.Errorf("replicaread: invalid pagination")
	}
	fetched, err := reader.fetchRows(ctx, account, config, view, nil, limit, offset)
	if err != nil {
		return Page{}, err
	}
	page := Page{Limit: limit, Offset: offset}
	if len(fetched) > limit {
		page.HasMore = true
		fetched = fetched[:limit]
	}
	page.Items = fetched
	return page, nil
}

// Record returns the row for one remote id, or false when the account has
// no such record. An id that is not an integer cannot match an Olist
// integer id, so it reports not found. It returns an error for an unknown
// resource or view or an empty account.
func (reader *Reader) Record(ctx context.Context, account, resource, remoteID string, view string) (Row, bool, error) {
	config, err := resolveResource(resource)
	if err != nil {
		return Row{}, false, err
	}
	if err := checkView(view); err != nil {
		return Row{}, false, err
	}
	if account == "" {
		return Row{}, false, fmt.Errorf("replicaread: account is required")
	}
	remoteValue, err := strconv.ParseInt(remoteID, 10, 64)
	if err != nil {
		return Row{}, false, nil
	}
	fetched, err := reader.fetchRows(ctx, account, config, view, &remoteValue, 1, 0)
	if err != nil {
		return Row{}, false, err
	}
	if len(fetched) == 0 {
		return Row{}, false, nil
	}
	return fetched[0], true, nil
}

// Coverage returns the sync state for account and resource. Status is
// "pending" when sync_progress holds no row for the account and the
// resource's endpoint yet. Complete is true only when the stored state is
// "done". It returns an error for an unknown resource or an empty account.
func (reader *Reader) Coverage(ctx context.Context, account, resource string) (Coverage, error) {
	config, err := resolveResource(resource)
	if err != nil {
		return Coverage{}, err
	}
	if account == "" {
		return Coverage{}, fmt.Errorf("replicaread: account is required")
	}
	if reader == nil || reader.database == nil {
		return Coverage{}, fmt.Errorf("replicaread: nil database")
	}
	var state sql.NullString
	var lastSuccess sql.NullString
	query := `SELECT state, last_success_at FROM sync_progress WHERE account_id = ? AND endpoint = ?`
	err = reader.database.QueryRowContext(ctx, query, account, config.endpoint).Scan(&state, &lastSuccess)
	if err == sql.ErrNoRows {
		return Coverage{Status: "pending"}, nil
	}
	if err != nil {
		return Coverage{}, fmt.Errorf("replicaread: read coverage: %w", err)
	}
	coverage := Coverage{Status: state.String}
	if lastSuccess.Valid {
		coverage.LastSuccessAt = lastSuccess.String
	}
	coverage.Complete = state.String == "done"
	return coverage, nil
}

// fetchRows reads up to limit+1 rows (one past the page so HasMore is
// exact) starting at offset, ordered by remote id. When onlyID is non-nil
// it reads that single id. Every query filters by account_id.
func (reader *Reader) fetchRows(ctx context.Context, account string, config resourceConfig, view string, onlyID *int64, limit, offset int) ([]Row, error) {
	if reader == nil || reader.database == nil {
		return nil, fmt.Errorf("replicaread: nil database")
	}
	selectClause, fromClause, orderClause := selectFor(config, view)
	query := "SELECT " + selectClause + " " + fromClause
	args := []any{account}
	if onlyID != nil {
		if config.table == "orders" && view == "summary" {
			query += " AND o.id = ?"
		} else {
			query += " AND id = ?"
		}
		args = append(args, *onlyID)
	}
	query += " " + orderClause + " LIMIT ? OFFSET ?"
	args = append(args, limit+1, offset)
	rows, err := reader.database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("replicaread: query %s: %w", config.table, err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("replicaread: read columns: %w", err)
	}
	var records []map[string]any
	for rows.Next() {
		record, err := scanRecord(rows, columns)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("replicaread: read %s: %w", config.table, err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("replicaread: read %s: %w", config.table, err)
	}
	fetched := make([]Row, 0, len(records))
	for _, record := range records {
		row, err := reader.buildRow(ctx, account, config.table, view, record)
		if err != nil {
			return nil, err
		}
		fetched = append(fetched, row)
	}
	return fetched, nil
}

// selectFor builds the SELECT list, FROM clause (with the cliente name
// join for the orders summary) and ordering for one resource and view.
func selectFor(config resourceConfig, view string) (string, string, string) {
	if view == "full" {
		// The full object is rebuilt per record (see full.go); the page
		// query only lists ids in order.
		if config.table == "orders" {
			return "o.id, o.synced_at",
				"FROM orders AS o WHERE o.account_id = ?",
				"ORDER BY o.id"
		}
		return "id, synced_at", "FROM " + config.table + " WHERE account_id = ?", "ORDER BY id"
	}
	switch config.table {
	case "products":
		return "id, sku, descricao, gtin, situacao, unidade, preco_cents, synced_at",
			"FROM products WHERE account_id = ?",
			"ORDER BY id"
	case "contacts":
		return "id, nome, cpf_cnpj, email, telefone, situacao, synced_at",
			"FROM contacts WHERE account_id = ?",
			"ORDER BY id"
	default:
		return "o.id, o.numero_pedido, o.data, o.data_criacao, o.situacao, o.cliente_id, " +
				"c.nome AS cliente_nome, o.valor_total_pedido_cents, o.valor_text, o.synced_at",
			"FROM orders AS o LEFT JOIN contacts AS c " +
				"ON c.account_id = o.account_id AND c.id = o.cliente_id " +
				"WHERE o.account_id = ?",
			"ORDER BY o.id"
	}
}

// scanRecord reads the current result row into a column-name map, decoding
// driver values into plain strings, integers and floats.
func scanRecord(rows *sql.Rows, columns []string) (map[string]any, error) {
	values := make([]any, len(columns))
	pointers := make([]any, len(columns))
	for index := range values {
		pointers[index] = &values[index]
	}
	if err := rows.Scan(pointers...); err != nil {
		return nil, fmt.Errorf("replicaread: scan row: %w", err)
	}
	record := make(map[string]any, len(columns))
	for index, column := range columns {
		record[column] = plainValue(values[index])
	}
	return record, nil
}

// plainValue converts driver values to plain Go values.
func plainValue(value any) any {
	switch typed := value.(type) {
	case []byte:
		return string(typed)
	default:
		return typed
	}
}

// buildRow assembles a Row from one scanned record. The full view rebuilds
// the Olist detail shape from the relational tables (see full.go); the
// summary view projects the summary contract.
func (reader *Reader) buildRow(ctx context.Context, account, table, view string, record map[string]any) (Row, error) {
	remoteID, ok := remoteText(record["id"])
	if !ok {
		return Row{}, fmt.Errorf("replicaread: row without id")
	}
	row := Row{RemoteID: remoteID, ObservedAt: observedText(record["synced_at"])}
	if view == "full" {
		remoteValue, err := strconv.ParseInt(remoteID, 10, 64)
		if err != nil {
			return Row{}, fmt.Errorf("replicaread: row without id")
		}
		fields, err := reader.fullFields(ctx, account, table, remoteValue)
		if err != nil {
			return Row{}, err
		}
		row.Fields = fields
		return row, nil
	}
	switch table {
	case "products":
		row.Fields = summarizeProduct(record)
	case "contacts":
		row.Fields = summarizeContact(record)
	default:
		row.Fields = summarizeOrder(record)
	}
	return row, nil
}

// remoteText renders an integer id column as a string.
func remoteText(value any) (string, bool) {
	switch typed := value.(type) {
	case int64:
		return strconv.FormatInt(typed, 10), true
	case float64:
		return strconv.FormatInt(int64(typed), 10), true
	case string:
		return typed, typed != ""
	case []byte:
		return string(typed), len(typed) > 0
	default:
		return "", false
	}
}

// observedText returns the synced_at timestamp, empty when unset.
func observedText(value any) string {
	if value == nil {
		return ""
	}
	text, _ := stringValue(value)
	return text
}

// stringValue renders a text column as a string.
func stringValue(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case []byte:
		return string(typed), true
	default:
		return "", false
	}
}

// copyPresent copies column into out under key when the value is non-NULL.
func copyPresent(out, record map[string]any, column, key string) {
	if value, ok := record[column]; ok && value != nil {
		out[key] = value
	}
}

// centsToReais converts an integer-cents money column to reais.
func centsToReais(value any) (float64, bool) {
	switch amount := value.(type) {
	case int64:
		return float64(amount) / 100, true
	case float64:
		return amount / 100, true
	default:
		return 0, false
	}
}

// summarizeProduct projects the products summary contract: id, sku,
// descricao, gtin, situacao, unidade, price (from preco_cents).
func summarizeProduct(record map[string]any) map[string]any {
	out := map[string]any{}
	copyPresent(out, record, "id", "id")
	copyPresent(out, record, "sku", "sku")
	copyPresent(out, record, "descricao", "descricao")
	copyPresent(out, record, "gtin", "gtin")
	copyPresent(out, record, "situacao", "situacao")
	copyPresent(out, record, "unidade", "unidade")
	if cents, ok := record["preco_cents"]; ok && cents != nil {
		if price, ok := centsToReais(cents); ok {
			out["price"] = price
		}
	}
	return out
}

// summarizeContact projects the customers summary contract: id, nome,
// cpfCnpj, email, telefone, situacao.
func summarizeContact(record map[string]any) map[string]any {
	out := map[string]any{}
	copyPresent(out, record, "id", "id")
	copyPresent(out, record, "nome", "nome")
	copyPresent(out, record, "cpf_cnpj", "cpfCnpj")
	copyPresent(out, record, "email", "email")
	copyPresent(out, record, "telefone", "telefone")
	copyPresent(out, record, "situacao", "situacao")
	return out
}

// summarizeOrder projects the orders summary contract: id, numeroPedido,
// data (data, else data_criacao), situacao, cliente (id and nome), and
// valorTotalPedido (cents, else valor_text).
func summarizeOrder(record map[string]any) map[string]any {
	out := map[string]any{}
	copyPresent(out, record, "id", "id")
	copyPresent(out, record, "numero_pedido", "numeroPedido")
	if data, ok := record["data"]; ok && data != nil {
		out["data"] = data
	} else if created, ok := record["data_criacao"]; ok && created != nil {
		out["data"] = created
	}
	copyPresent(out, record, "situacao", "situacao")
	if clientID, ok := record["cliente_id"]; ok && clientID != nil {
		cliente := map[string]any{"id": clientID}
		if name, ok := record["cliente_nome"]; ok && name != nil {
			cliente["nome"] = name
		}
		out["cliente"] = cliente
	}
	if cents, ok := record["valor_total_pedido_cents"]; ok && cents != nil {
		if total, ok := centsToReais(cents); ok {
			out["valorTotalPedido"] = total
		}
	} else if text, ok := record["valor_text"]; ok && text != nil {
		if raw, ok := stringValue(text); ok {
			if parsed, err := strconv.ParseFloat(raw, 64); err == nil {
				out["valorTotalPedido"] = parsed
			} else {
				out["valorTotalPedido"] = raw
			}
		}
	}
	return out
}
