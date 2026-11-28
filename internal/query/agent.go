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
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

type AgentResource string

const (
	AgentOrders      AgentResource = "pedido"
	AgentCustomers   AgentResource = "contato"
	AgentProducts    AgentResource = "produto"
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

type Coverage struct {
	InitialLoadDone bool       `json:"initial_load_done"`
	LastSync        *time.Time `json:"last_sync"`
	LagSeconds      *int64     `json:"lag_seconds"`
	SyncFailed      bool       `json:"sync_failed"`
	Fresh           bool       `json:"fresh"`
}

type AgentPage struct {
	Rows      []json.RawMessage
	NextID    int64
	Coverage  Coverage
	Complete  bool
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
	if resource == AgentCustomers && name == "codigo" {
		return " AND p.codigo=$%d::text", value, true
	}
	return " AND p.situacao=$%d::text", value, name == "situacao" && (resource == AgentCustomers || resource == AgentProducts)
}

// ReadAgent returns one bounded page for an account selected by policy.
func (q *Agent) ReadAgent(ctx context.Context, accountID string, request AgentRequest) (AgentPage, error) {
	statement, args, err := agentQuery(accountID, request)
	if err != nil {
		return AgentPage{}, err
	}
	tx, err := replica.BeginSnapshotRead(ctx, q.pool, []string{accountID})
	if err != nil {
		return AgentPage{}, err
	}
	defer rollbackRead(ctx, tx)
	page, err := scanAgentPage(ctx, tx, statement, args, request.Limit)
	if err != nil {
		return AgentPage{}, err
	}
	var ready, detailsReady = true, true
	if request.Resource == AgentOrders && request.ID == 0 {
		err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT ready FROM replica.pedido_scan WHERE account_id=$1), false),
 CASE WHEN $2::boolean THEN NOT EXISTS (SELECT FROM replica.pedido WHERE account_id=$1 AND deleted_at IS NULL
 AND (detail IS NULL OR detail_pending)) ELSE true END`, accountID, request.ProductID != 0).Scan(&ready, &detailsReady)
		if err != nil {
			return AgentPage{}, err
		}
	}
	page.Coverage, err = readCoverage(ctx, tx, accountID, request.Resource)
	if err != nil {
		return AgentPage{}, err
	}
	page.Complete = page.Coverage.Fresh && !page.Coverage.SyncFailed && ready && (request.ProductID == 0 || detailsReady) &&
		request.AfterID == 0 && page.NextID == 0 && !page.Truncated && (request.ID == 0 || len(page.Rows) == 1)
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

func readCoverage(ctx context.Context, tx pgx.Tx, accountID string, resource AgentResource) (Coverage, error) {
	var coverage Coverage
	var lag *time.Duration
	err := tx.QueryRow(ctx, `SELECT initial_load_done, last_sync, lag, sync_failed
 FROM replica.read_coverage($1,$2)`, accountID, string(resource)).
		Scan(&coverage.InitialLoadDone, &coverage.LastSync, &lag, &coverage.SyncFailed)
	if errors.Is(err, pgx.ErrNoRows) {
		return coverage, nil
	}
	if err != nil {
		return coverage, err
	}
	age, current := replica.SyncedResource(string(resource)).Freshness(time.Now(), coverage.InitialLoadDone, coverage.LastSync, lag)
	coverage.Fresh = current
	if coverage.LastSync != nil {
		seconds := int64(age.Round(time.Second) / time.Second)
		coverage.LagSeconds = &seconds
	}
	return coverage, nil
}

func agentQuery(accountID string, request AgentRequest) (string, []any, error) {
	var projection, source, summary string
	switch request.Resource {
	case AgentOrders:
		projection = `jsonb_build_object('id',p.olist_id,'numeroPedido',p.numero,'situacao',p.situacao,
 'origemPedido',p.origem,'valor',p.valor,'dataCriacao',p.data_criacao,'customer_id',p.list_item->'cliente'->'id')`
		if request.ID != 0 {
			projection = "p.detail"
		}
		summary = `jsonb_build_object('count',count(*),'orders_with_value',count(p.valor),'total_value',sum(p.valor))`
		source = "replica.pedido p"
	case AgentCustomers:
		projection = `jsonb_build_object('id',p.olist_id,'nome',p.nome,'codigo',p.codigo,'situacao',p.situacao)`
		if request.ID != 0 {
			projection += ` || jsonb_build_object('tipoPessoa',p.tipo_pessoa)`
		}
		source = "replica.contato p"
	case AgentProducts:
		projection = `jsonb_build_object('id',p.olist_id,'nome',p.nome,'sku',p.sku,'situacao',p.situacao)`
		if request.ID != 0 {
			projection += ` || jsonb_build_object('tipo',p.tipo,'price',p.preco)`
		}
		source = "replica.produto p"
	default:
		return "", nil, errors.New("unknown replica resource")
	}
	var predicates strings.Builder
	predicates.WriteString(" WHERE p.account_id=$1 AND p.deleted_at IS NULL")
	args := []any{accountID}
	add := func(predicate string, value any) {
		args = append(args, value)
		fmt.Fprintf(&predicates, predicate, len(args))
	}
	if request.Resource == AgentOrders {
		predicates.WriteString(" AND p.missed_scans=0")
		if request.ID == 0 {
			predicates.WriteString(" AND p.list_item IS NOT NULL")
		}
	}
	if request.ID != 0 {
		add(" AND p.olist_id=$%d::bigint", request.ID)
		if request.Resource == AgentOrders {
			predicates.WriteString(" AND p.detail IS NOT NULL AND NOT p.detail_pending")
		} else {
			predicates.WriteString(" AND p.detail_loaded")
		}
	}
	if request.CustomerID != 0 {
		add(" AND p.list_item->'cliente'->'id'=to_jsonb($%d::bigint)", request.CustomerID)
	}
	if request.ProductID != 0 {
		add(` AND NOT p.detail_pending AND EXISTS (SELECT FROM replica.pedido_item i
 JOIN replica.produto pr ON pr.account_id=i.account_id AND pr.id=i.produto_id
 WHERE i.account_id=p.account_id AND i.pedido_id=p.id AND i.deleted_at IS NULL AND pr.olist_id=$%d::bigint)`, request.ProductID)
	}
	if request.Name != "" {
		add(" AND strpos(lower(p.nome),lower($%d::text)) > 0", request.Name)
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
	if request.ID == 0 {
		if request.Limit < 1 || request.Limit > AgentRowLimit {
			return "", nil, errors.New("invalid replica row limit")
		}
		add(" AND p.olist_id>$%d::bigint", request.AfterID)
		add(" ORDER BY p.olist_id LIMIT $%d::int", request.Limit+1)
		maxBytes = agentRowBytes
	}
	return boundAgentRows("SELECT p.olist_id AS id,"+projection+" AS data FROM "+source+predicates.String(), maxBytes), args, nil
}

func boundAgentRows(statement string, maxBytes int) string {
	return "SELECT id, CASE WHEN octet_length(data::text)<=" + strconv.Itoa(maxBytes) +
		" THEN data END FROM (" + statement + ") result ORDER BY id"
}
