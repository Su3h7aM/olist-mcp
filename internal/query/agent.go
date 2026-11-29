package query

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

type AgentResource string

const (
	AgentOrders      AgentResource = replica.OrdersName
	AgentContacts    AgentResource = replica.ContactsName
	AgentProducts    AgentResource = replica.ProductsName
	AgentRowLimit                  = 25
	agentRowBytes                  = 8 << 10
	agentDetailBytes               = 32 << 10
)

type Agent struct{ pool *pgxpool.Pool }

func NewAgent(pool *pgxpool.Pool) *Agent { return &Agent{pool: pool} }

type AgentRequest struct {
	Resource   AgentResource
	Filters    url.Values
	ID         int64
	CustomerID int64
	ProductID  int64
	Name       string
	SKU        string
	Limit      int
	AfterID    int64
	Summary    bool
}

type AgentPage struct {
	Rows      []json.RawMessage
	NextID    int64
	Ready     bool
	Truncated bool
}

func AgentFiltersSupported(resource AgentResource, filters url.Values) bool {
	for name, values := range filters {
		if len(values) != 1 {
			return false
		}
		if _, _, ok := agentPredicate(resource, name, values[0]); !ok {
			return false
		}
	}
	return true
}

func agentPredicate(resource AgentResource, name, value string) (string, any, bool) {
	if resource == AgentOrders {
		predicate, number, ok := orderPredicate(name, value)
		return predicate, number, ok
	}
	if resource == AgentContacts && name == "codigo" {
		return " AND p.code=$%d::text", value, true
	}
	return " AND p.status=$%d::text", value, name == "situacao" && (resource == AgentContacts || resource == AgentProducts)
}

// ReadAgent returns one bounded page for an account selected by policy.
func (q *Agent) ReadAgent(ctx context.Context, accountID string, request AgentRequest) (AgentPage, error) {
	if !AgentFiltersSupported(request.Resource, request.Filters) {
		return AgentPage{}, nil
	}
	statement, args, err := agentQuery(accountID, request)
	if err != nil {
		return AgentPage{}, err
	}
	tx, err := replica.BeginSnapshotRead(ctx, q.pool, []string{accountID})
	if err != nil {
		return AgentPage{}, err
	}
	defer rollbackRead(ctx, tx)
	if request.ID == 0 {
		resource := replica.SyncedResource(string(request.Resource))
		ready, err := resource.SweepReady(ctx, tx, accountID)
		if err != nil || !ready {
			return AgentPage{}, err
		}
		fresh, err := listFresh(ctx, tx, accountID, resource)
		if err != nil || !fresh {
			return AgentPage{}, err
		}
		if request.ProductID != 0 || request.Resource != AgentOrders && request.Filters.Has("situacao") {
			detailsReady, err := resource.DetailsReady(ctx, tx, accountID)
			if err != nil || !detailsReady {
				return AgentPage{}, err
			}
		}
	}
	page, err := scanAgentPage(ctx, tx, statement, args, request.Limit)
	if err != nil {
		return AgentPage{}, err
	}
	if !request.Summary {
		for index, row := range page.Rows {
			page.Rows[index], err = ProjectAgentRow(request, row)
			if err != nil {
				return AgentPage{}, err
			}
		}
	}
	page.Ready = request.ID == 0 || len(page.Rows) == 1 || page.Truncated
	return page, tx.Commit(ctx)
}

func scanAgentPage(ctx context.Context, tx pgx.Tx, statement string, args []any, limit int) (AgentPage, error) {
	page := AgentPage{Rows: []json.RawMessage{}}
	rows, err := tx.Query(ctx, statement, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	var previousID int64
	seen := 0
	for rows.Next() {
		var id int64
		var value []byte
		if err := rows.Scan(&id, &value); err != nil {
			return AgentPage{}, err
		}
		if limit > 0 && seen == limit {
			page.NextID = previousID
			break
		}
		seen++
		previousID = id
		if value == nil {
			page.Truncated = true
			continue
		}
		page.Rows = append(page.Rows, json.RawMessage(value))
	}
	rows.Close()
	return page, rows.Err()
}

func agentQuery(accountID string, request AgentRequest) (string, []any, error) {
	var source, summary string
	switch request.Resource {
	case AgentOrders:
		summary = `jsonb_build_object('count',count(*),'orders_with_value',count(p.total_value),'total_value',sum(p.total_value))`
		source = "replica.orders p"
	case AgentContacts:
		source = "replica.contacts p"
	case AgentProducts:
		source = "replica.products p"
	default:
		return "", nil, errors.New("unknown replica resource")
	}
	var predicates strings.Builder
	predicates.WriteString(" WHERE p.account_id=$1 AND p.deleted_at IS NULL AND p.missed_scans=0")
	args := []any{accountID}
	add := func(predicate string, value any) {
		args = append(args, value)
		fmt.Fprintf(&predicates, predicate, len(args))
	}
	if request.ID == 0 {
		predicates.WriteString(" AND p.list_item IS NOT NULL")
	}
	if request.ID != 0 {
		add(" AND p.olist_id=$%d::bigint", request.ID)
		predicates.WriteString(" AND p.detail IS NOT NULL AND NOT p.detail_pending")
		add(" AND p."+detailCurrent, replica.SyncedResource(string(request.Resource)).Interval)
	}
	if request.CustomerID != 0 {
		add(" AND p.list_item->'cliente'->'id'=to_jsonb($%d::bigint)", request.CustomerID)
	}
	if request.ProductID != 0 {
		add(` AND NOT p.detail_pending AND EXISTS (SELECT FROM replica.order_items i
 JOIN replica.products pr ON pr.account_id=i.account_id AND pr.id=i.product_id
 WHERE i.account_id=p.account_id AND i.order_id=p.id AND i.deleted_at IS NULL AND pr.olist_id=$%d::bigint)`, request.ProductID)
	}
	if request.Name != "" {
		add(" AND strpos(lower(p.name),lower($%d::text)) > 0", request.Name)
	}
	if request.SKU != "" {
		add(" AND p.sku=$%d::text", request.SKU)
	}
	names := make([]string, 0, len(request.Filters))
	for name := range request.Filters {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		values := request.Filters[name]
		if len(values) != 1 {
			return "", nil, errors.New("unsupported replica filter")
		}
		predicate, value, ok := agentPredicate(request.Resource, name, values[0])
		if !ok {
			return "", nil, errors.New("unsupported replica filter")
		}
		add(predicate, value)
	}
	if request.Summary {
		if summary == "" {
			summary = "jsonb_build_object('count',count(*))"
		}
		return boundAgentRows("SELECT 0::bigint AS id,"+summary+" AS data FROM "+source+predicates.String(), agentRowBytes), args, nil
	}
	maxBytes := agentDetailBytes
	projection := "p.detail"
	if request.ID == 0 {
		projection = "p.list_item"
		if request.Limit < 1 || request.Limit > AgentRowLimit {
			return "", nil, errors.New("invalid replica row limit")
		}
		add(" AND p.olist_id>$%d::bigint", request.AfterID)
		add(" ORDER BY p.olist_id LIMIT $%d::int", request.Limit+1)
		maxBytes = agentRowBytes
	}
	return boundAgentRows("SELECT p.olist_id AS id,"+projection+" AS data FROM "+source+predicates.String(), maxBytes), args, nil
}

func ProjectAgentRow(request AgentRequest, body json.RawMessage) (json.RawMessage, error) {
	var raw map[string]json.RawMessage
	var id int64
	if json.Unmarshal(body, &raw) != nil || json.Unmarshal(raw["id"], &id) != nil || id <= 0 {
		return nil, errors.New("invalid ERP record")
	}
	result := map[string]json.RawMessage{"id": raw["id"], "situacao": raw["situacao"]}
	switch request.Resource {
	case AgentOrders:
		if request.ID != 0 {
			return body, nil
		}
		for _, field := range []string{"numeroPedido", "origemPedido", "dataCriacao"} {
			result[field] = raw[field]
		}
		value, err := AgentOrderValue(raw["valor"])
		if err != nil {
			return nil, err
		}
		if value != nil {
			result["valor"] = json.RawMessage(value.String())
		} else {
			result["valor"] = nil
		}
		var customer struct{ ID json.RawMessage }
		_ = json.Unmarshal(raw["cliente"], &customer)
		result["customer_id"] = customer.ID
	case AgentContacts:
		result["nome"], result["codigo"] = raw["nome"], raw["codigo"]
		if request.ID != 0 {
			result["tipoPessoa"] = raw["tipoPessoa"]
		}
	case AgentProducts:
		result["nome"], result["sku"] = raw["descricao"], raw["sku"]
		if len(result["nome"]) == 0 {
			result["nome"] = raw["nome"]
		}
		if request.ID != 0 {
			var prices struct{ Preco json.RawMessage }
			_ = json.Unmarshal(raw["precos"], &prices)
			result["tipo"], result["price"] = raw["tipo"], prices.Preco
		}
	}
	return json.Marshal(result)
}

func AgentOrderValue(raw json.RawMessage) (*json.Number, error) {
	if len(raw) == 0 || string(raw) == `""` {
		return nil, nil
	}
	var value *json.Number
	err := json.Unmarshal(raw, &value)
	return value, err
}

func AgentRowFits(request AgentRequest, body []byte) bool {
	if request.ID != 0 {
		return len(body) <= agentDetailBytes
	}
	return len(body) <= agentRowBytes
}

func boundAgentRows(statement string, maxBytes int) string {
	return "SELECT id, CASE WHEN octet_length(data::text)<=" + strconv.Itoa(maxBytes) +
		" THEN data END FROM (" + statement + ") result ORDER BY id"
}
