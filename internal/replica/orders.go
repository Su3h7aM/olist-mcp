package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	ListOrders      = "ListarPedidosAction"
	GetOrder        = "ObterPedidoAction"
	GetOrderMarkers = "ObterMarcadoresPedidoAction"
)

// OrderPage is an upstream list page. The metadata must agree with the records.
type OrderPage struct {
	Items []json.RawMessage                    `json:"itens"`
	Page  struct{ Limit, Offset, Total int64 } `json:"paginacao"`
}

// DecodeListPage validates pagination and detects short upstream pages.
func DecodeListPage(body []byte, limit, offset int64) (OrderPage, error) {
	var p OrderPage
	var shape map[string]json.RawMessage
	var metadata struct{ Limit, Offset, Total *int64 }
	if json.Unmarshal(body, &shape) != nil || len(shape) != 2 ||
		json.Unmarshal(shape["paginacao"], &metadata) != nil || metadata.Limit == nil || metadata.Offset == nil || metadata.Total == nil ||
		json.Unmarshal(shape["itens"], &p.Items) != nil || p.Items == nil ||
		*metadata.Limit != limit || *metadata.Offset != offset || *metadata.Total < 0 || int64(len(p.Items)) != min(limit, max(*metadata.Total-offset, 0)) {
		return p, errors.New("invalid order list page")
	}
	p.Page.Limit, p.Page.Offset, p.Page.Total = limit, offset, *metadata.Total
	return p, nil
}

func DecodeOrderPage(body []byte, limit, offset int64) (OrderPage, error) {
	p, err := DecodeListPage(body, limit, offset)
	if err != nil {
		return p, err
	}
	ids := make(map[int64]bool, len(p.Items))
	for _, item := range p.Items {
		_, id, err := orderFields(item, listFields)
		if err != nil || ids[id] {
			return p, errors.New("invalid order list item")
		}
		ids[id] = true
	}
	return p, nil
}

var listFields = strings.Fields("id situacao numeroPedido ecommerce dataCriacao dataPrevista dataLimiteDespacho cliente valor vendedor transportador origemPedido")
var detailFields = strings.Fields("id numeroPedido idNotaFiscal dataFaturamento valorTotalProdutos valorTotalPedido listaPreco cliente enderecoEntrega ecommerce transportador deposito vendedor naturezaOperacao intermediador pagamento itens pagamentosIntegrados situacao data dataEntrega numeroOrdemCompra valorDesconto valorFrete valorFretePagoEmpresa valorOutrasDespesas dataPrevista dataEnvio dataLimiteDespacho observacoes observacoesInternas origemPedido notaFiscal marcadores")

type fields map[string]json.RawMessage

func (f fields) id(name string) int64 {
	var id int64
	if json.Unmarshal(f[name], &id) != nil {
		return 0
	}
	return id
}

func (f fields) nested(name string) fields {
	var value fields
	_ = json.Unmarshal(f[name], &value)
	return value
}

func orderFields(body []byte, allowed []string) (fields, int64, error) {
	var f fields
	if json.Unmarshal(body, &f) != nil || f.id("id") <= 0 || len(f["numeroPedido"]) == 0 {
		return nil, 0, errors.New("invalid order record")
	}
	for name := range f {
		if !slices.Contains(allowed, name) {
			return nil, 0, errors.New("unknown order field")
		}
	}
	return f, f.id("id"), nil
}

// OrderTx is the database work needed to store one observation.
type OrderTx interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func lockOrders(ctx context.Context, tx OrderTx, account string) error {
	// Serialize short replica writes for an account. There is no lock during HTTP calls.
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(826, hashtext($1))", account)
	return err
}

// ReserveOrderRevision reserves a revision before an upstream read starts.
func ReserveOrderRevision(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (int64, error) {
	var revision int64
	err := db.QueryRow(ctx, "SELECT nextval('replica.observation_revision')").Scan(&revision)
	return revision, err
}

// ConfirmOrderWrite fences observations that started before this Olist success.
// If read-back fails, the next detail read or sync still sees a pending record.
func ConfirmOrderWrite(ctx context.Context, tx OrderTx, account string, id, revision int64) error {
	if err := lockOrders(ctx, tx, account); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO replica.pedido AS p (account_id, olist_id, raw, revision, write_revision, detail_pending)
 VALUES ($1,$2,'{}'::jsonb,$3,$3,true)
 ON CONFLICT (account_id,olist_id) DO UPDATE SET write_revision=excluded.write_revision,
 detail_pending=p.detail_pending OR p.revision < excluded.write_revision,
 markers=CASE WHEN p.markers_revision >= excluded.write_revision THEN p.markers END
 WHERE p.write_revision < excluded.write_revision`, account, id, revision); err != nil {
		return err
	}
	// A sweep started before confirmation cannot publish the current order list.
	_, err := tx.Exec(ctx, "DELETE FROM replica.pedido_scan WHERE account_id=$1 AND revision < $2", account, revision)
	return err
}

// StoreOrderPage saves list observations. scan is nonzero for an unfiltered
// sweep. updated is true for the incremental updates selected by Olist.
func StoreOrderPage(ctx context.Context, tx OrderTx, account string, page OrderPage, revision, scan int64, updated bool) error {
	if err := lockOrders(ctx, tx, account); err != nil {
		return err
	}
	for i, body := range page.Items {
		f, id, err := orderFields(body, listFields)
		if err != nil {
			return err
		}
		if scan == 0 {
			// The upstream sort key is unknown. A changed summary needs a
			// new ordering observation before the replica can page again.
			if _, err := tx.Exec(ctx, `UPDATE replica.pedido_scan s SET ready=false
 WHERE s.account_id=$1 AND s.ready AND NOT EXISTS (
  SELECT FROM replica.pedido p WHERE p.account_id=s.account_id AND p.olist_id=$2
   AND p.scan_revision=s.revision AND (p.list_item=$3 OR p.list_revision >= $4)
 )`, account, id, body, revision); err != nil {
				return err
			}
		}
		refs, err := storeOrderReferences(ctx, tx, account, f, revision, false)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO replica.pedido AS p (account_id, olist_id, list_item, raw, revision, list_revision, detail_pending,
 numero, situacao, origem, valor, data_criacao, numero_ecommerce, contato_id, transportador_id, vendedor_id, ecommerce_id)
SELECT $1, $2, $3, $3, $4, $4, true,
 (r->>'numeroPedido')::bigint, (r->>'situacao')::bigint, (r->>'origemPedido')::bigint, NULLIF(r->>'valor', '')::numeric,
 r->>'dataCriacao', r->'ecommerce'->>'numeroPedidoEcommerce', $5, $6, $7, $8 FROM (SELECT $3::jsonb r) s
ON CONFLICT (account_id, olist_id) DO UPDATE SET
 list_item = excluded.list_item, list_revision = excluded.list_revision, numero = excluded.numero,
 situacao = excluded.situacao, origem = excluded.origem, valor = excluded.valor, data_criacao = excluded.data_criacao,
 numero_ecommerce = excluded.numero_ecommerce,
 contato_id = CASE WHEN p.detail IS NULL THEN excluded.contato_id ELSE p.contato_id END,
 transportador_id = CASE WHEN p.detail IS NULL THEN excluded.transportador_id ELSE p.transportador_id END,
 vendedor_id = CASE WHEN p.detail IS NULL THEN excluded.vendedor_id ELSE p.vendedor_id END,
 ecommerce_id = CASE WHEN p.detail IS NULL THEN excluded.ecommerce_id ELSE p.ecommerce_id END,
 detail_pending = p.detail_pending OR (p.revision < excluded.revision AND ($9 OR p.list_item IS DISTINCT FROM excluded.list_item)),
 raw = CASE WHEN p.detail IS NULL THEN excluded.raw ELSE p.raw END,
 revision = CASE WHEN p.detail IS NULL THEN excluded.revision ELSE p.revision END,
 synced_at = excluded.synced_at, deleted_at = NULL, missed_scans=0
WHERE p.write_revision <= excluded.revision AND (p.deleted_at IS NULL OR p.revision < excluded.revision)
 AND replica.observation_is_current(COALESCE(p.list_revision, 0), excluded.list_revision, NULL, NULL)`,
			account, id, body, revision, refs["contato"], refs["transportador"], refs["vendedor"], refs["ecommerce"], updated); err != nil {
			return err
		}
		if scan != 0 {
			tag, err := tx.Exec(ctx, `UPDATE replica.pedido SET scan_revision=$3, list_position=$4, missed_scans=0
    WHERE account_id=$1 AND olist_id=$2 AND scan_revision IS DISTINCT FROM $3 AND list_item=$5 AND deleted_at IS NULL AND write_revision <= $3`, account, id, scan, page.Page.Offset+int64(i), body)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return ErrOrderSweepChanged
			}
		}
	}
	return nil
}

// StoreOrderDetail saves the detail and replaces its items in the same transaction.
func StoreOrderDetail(ctx context.Context, tx OrderTx, account string, upstreamID, revision int64, body []byte) error {
	f, id, err := orderFields(body, detailFields)
	if err != nil || id != upstreamID {
		return errors.New("invalid order detail")
	}
	var items []json.RawMessage
	if data := f["itens"]; data != nil && json.Unmarshal(data, &items) != nil {
		return errors.New("invalid order items")
	}
	if err := lockOrders(ctx, tx, account); err != nil {
		return err
	}
	refs, err := storeOrderReferences(ctx, tx, account, f, revision, true)
	if err != nil {
		return err
	}
	refNames := []string{"contato", "transportador", "vendedor", "deposito", "forma_envio", "forma_frete", "lista_preco", "natureza_operacao", "intermediador", "forma_recebimento", "meio_pagamento", "categoria_receita_despesa", "nota_fiscal", "ecommerce"}
	columns, values, assignments := []string{}, []string{}, []string{}
	var markers json.RawMessage
	if validMarkers(f["marcadores"]) {
		markers = f["marcadores"]
	}
	args := []any{account, id, body, revision, markers}
	for _, name := range refNames {
		column := name + "_id"
		columns = append(columns, column)
		args = append(args, refs[name])
		values = append(values, fmt.Sprintf("$%d", len(args)))
		assignments = append(assignments, column+"=excluded."+column)
	}
	var localID int64
	err = tx.QueryRow(ctx, `INSERT INTO replica.pedido AS p (account_id, olist_id, detail, raw, revision, markers, markers_revision, `+strings.Join(columns, ",")+`)
VALUES ($1,$2,$3,$3,$4,$5,$4,`+strings.Join(values, ",")+`)
ON CONFLICT (account_id,olist_id) DO UPDATE SET detail=excluded.detail, raw=excluded.raw, revision=excluded.revision,
 synced_at=excluded.synced_at, deleted_at=NULL, missed_scans=0, detail_pending=COALESCE(p.list_revision > excluded.revision,false),
 markers=CASE WHEN p.markers_revision > excluded.revision THEN p.markers ELSE excluded.markers END,
 markers_revision=GREATEST(p.markers_revision,excluded.markers_revision),
 `+strings.Join(assignments, ",")+`
WHERE p.write_revision <= excluded.revision
 AND (replica.observation_is_current(p.revision, excluded.revision, p.olist_updated_at, excluded.olist_updated_at)
 OR (p.detail IS NULL AND p.deleted_at IS NULL AND excluded.revision = p.revision))
RETURNING id`, args...).Scan(&localID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM replica.pedido_item WHERE pedido_id=$1", localID); err != nil {
		return err
	}
	for ordinal, item := range items {
		var row fields
		if json.Unmarshal(item, &row) != nil || row == nil {
			return errors.New("invalid order item")
		}
		product, err := StoreReference(ctx, tx, account, "produto", revision, row["produto"], false)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO replica.pedido_item (account_id,pedido_id,produto_id,ordinal,raw,revision,quantidade,valor_unitario)
 VALUES ($1,$2,$3,$4,$5,$6,($5::jsonb->>'quantidade')::numeric,($5::jsonb->>'valorUnitario')::numeric)`,
			account, localID, product, ordinal, item, revision); err != nil {
			return err
		}
	}
	return nil
}

func validMarkers(body []byte) bool {
	var markers []fields
	return json.Unmarshal(body, &markers) == nil && markers != nil && !slices.ContainsFunc(markers, func(f fields) bool {
		return f == nil || len(f) != 0 && (len(f) != 1 || f["descricao"] == nil)
	})
}

// StoreMarkers stores the independent order markers response, which has its own revision.
func StoreMarkers(ctx context.Context, tx OrderTx, account string, id, revision int64, body []byte) error {
	if id <= 0 || !validMarkers(body) {
		return errors.New("invalid order markers")
	}
	if err := lockOrders(ctx, tx, account); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO replica.pedido AS p (account_id,olist_id,raw,revision,markers,markers_revision)
 VALUES ($1,$2,$3,$4,$3,$4)
 ON CONFLICT (account_id,olist_id) DO UPDATE SET markers=excluded.markers, markers_revision=excluded.markers_revision
 WHERE p.deleted_at IS NULL AND p.write_revision <= excluded.markers_revision
 AND replica.observation_is_current(COALESCE(p.markers_revision,0), excluded.markers_revision, NULL, NULL)`, account, id, body, revision)
	return err
}
