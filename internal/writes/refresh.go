package writes

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

type refreshRoute struct {
	op     catalog.Operation
	spec   replica.ResourceSpec
	detail bool
}

type refreshTarget struct {
	refreshRoute
	path         string
	id, parentID int64
	mutationPath string
	params       url.Values
}

func (target refreshTarget) request() olist.Request {
	params := target.params
	if target.isParentPage() {
		params = url.Values{"limit": {strconv.Itoa(parentPageLimit)}, "offset": {"0"}}
	}
	return olist.Request{Path: target.path, RawQuery: params.Encode()}
}

func (target refreshTarget) isParentPage() bool {
	return target.op.ID == target.spec.ListOperation && target.spec.StoreParentPage != nil
}

type responseTarget struct {
	path, field, array string
}

// Some success responses name records outside the path of the mutation.
var responseTargets = map[string][]responseTarget{
	"GerarVendaDoOrcamentoAction":                        {{path: "/pedidos/{id}", field: "id"}},
	"GerarNotaFiscalPedidoAction":                        {{path: "/notas/{id}", field: "id"}},
	"GerarNotaFiscalOrdemServicoAction":                  {{path: "/notas/{id}", field: "id"}},
	"IncluirXmlNotaFiscalAction":                         {{path: "/notas/{id}", field: "idNota"}},
	"IncluirXmlNotaFiscalConsumidorAction":               {{path: "/notas/{id}", field: "idNota"}},
	"IncluirXmlNotaFiscalFornecedorAction":               {{path: "/notas/{id}", field: "idNota"}},
	"IncluirLancamentoMovimentacaoExtratoBancarioAction": {{path: "/caixa/{id}", field: "id"}},
	"IncluirCustosProdutosAction":                        {{path: "/produtos/{id}/custos", field: "idProduto", array: "."}},
	"OneStepShippingAction": {
		{path: "/expedicao/{id}", field: "idAgrupamento", array: "itens"},
		{path: "/pedidos/{id}", field: "idPedido", array: "itens"},
	},
}

var responseIDFields = map[string]string{"CriarCrmAssuntoAcaoAction": "idAcao"}

// Brands have a filtered list in place of a known-ID read.
var listFilters = map[string]struct{ query, field string }{
	replica.ListBrands: {query: "descricao", field: "descricao"},
}

func replicaRefreshRoutes(specs []replica.ResourceSpec) map[string]refreshRoute {
	routes := make(map[string]refreshRoute)
	for _, spec := range specs {
		for _, entry := range []struct {
			operation string
			enabled   bool
			detail    bool
		}{
			{spec.Detail.Operation, spec.Detail.Store != nil || spec.Reference, true},
			{spec.MarkerOperation, spec.StoreMarkers != nil, false},
			{spec.ListOperation, spec.StoreParentPage != nil || spec.StorePage != nil && spec.Detail.Operation == "", false},
		} {
			if !entry.enabled {
				continue
			}
			op, ok := catalog.ByID(entry.operation)
			if ok && op.Method == http.MethodGet && op.JSON {
				routes[op.ID] = refreshRoute{op: op, spec: spec, detail: entry.detail}
			}
		}
	}
	return routes
}

func readBackTargets(routes map[string]refreshRoute, intent Intent, requestBody, responseBody []byte) []refreshTarget {
	var targets []refreshTarget
	seen := make(map[string]bool)
	var add func(string, int64)
	add = func(path string, id int64) {
		primary, ok := closestRefresh(routes, path, id)
		if !ok || seen[primary.path] {
			return
		}
		// Load parent details first so the child recorder has a parent row.
		if primary.op.ID == primary.spec.MarkerOperation || primary.spec.Parent.Name != "" {
			add(primary.path[:strings.LastIndexByte(primary.path, '/')], 0)
		}
		if filter, ok := listFilters[primary.op.ID]; ok {
			var fields map[string]json.RawMessage
			var value string
			if json.Unmarshal(requestBody, &fields) == nil && json.Unmarshal(fields[filter.field], &value) == nil && value != "" {
				primary.params = url.Values{filter.query: {value}}
			}
		}
		primary.mutationPath = path
		targets = append(targets, primary)
		seen[primary.path] = true
	}
	idField := responseIDFields[intent.OperationID]
	if idField == "" {
		idField = "id"
	}
	add(intent.Path, readID(responseBody, idField))
	for _, target := range responseTargets[intent.OperationID] {
		for _, record := range target.records(responseBody) {
			if id := readID(record, target.field); id > 0 {
				path := strings.Replace(target.path, "{id}", strconv.FormatInt(id, 10), 1)
				add(path, 0)
			}
		}
	}
	return targets
}

// A write whose response omitted its ID still invalidates windows of the
// root that owns the route. The next whole sweep can resolve that fence.
func (s *Service) windowWrites(path string, targets []refreshTarget, orderID int64) []windowWrite {
	var writes []windowWrite
	root, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	for _, target := range targets {
		if target.id > 0 && target.spec.Parent.Name == "" && len(target.spec.WindowMappings()) > 0 &&
			(target.op.ID != replica.GetOrder || target.id != orderID) {
			writes = append(writes, windowWrite{target.spec.Resource, target.id})
		}
	}
	op, ok := catalog.Find(http.MethodGet, "/"+root)
	if !ok {
		return writes
	}
	for _, spec := range s.specs {
		if spec.ListOperation != op.ID || len(spec.WindowMappings()) == 0 {
			continue
		}
		for _, target := range targets {
			if target.id > 0 && target.spec.Resource == spec.Resource {
				return writes
			}
		}
		return append(writes, windowWrite{resource: spec.Resource})
	}
	return writes
}

func (target responseTarget) records(body json.RawMessage) []json.RawMessage {
	if target.array == "" {
		return []json.RawMessage{body}
	}
	if target.array != "." {
		var properties map[string]json.RawMessage
		if json.Unmarshal(body, &properties) != nil {
			return nil
		}
		body = properties[target.array]
	}
	var records []json.RawMessage
	if json.Unmarshal(body, &records) != nil {
		return nil
	}
	return records
}

func closestRefresh(routes map[string]refreshRoute, path string, createdID int64) (refreshTarget, bool) {
	if createdID > 0 {
		if target, ok := exactRefresh(routes, path+"/"+strconv.FormatInt(createdID, 10)); ok && target.detail {
			return target, true
		}
	}
	for path != "" {
		if target, ok := exactRefresh(routes, path); ok {
			return target, true
		}
		path = path[:strings.LastIndexByte(path, '/')]
	}
	return refreshTarget{}, false
}

func exactRefresh(routes map[string]refreshRoute, path string) (refreshTarget, bool) {
	op, ok := catalog.Find(http.MethodGet, path)
	if !ok {
		return refreshTarget{}, false
	}
	route, ok := routes[op.ID]
	if !ok {
		return refreshTarget{}, false
	}
	var id, parentID int64
	if len(op.PathParams) != 0 {
		parts := strings.Split(path, "/")
		for i, segment := range strings.Split(op.Path, "/") {
			if strings.HasPrefix(segment, "{") {
				parentID = id
				id, _ = strconv.ParseInt(parts[i], 10, 64)
			}
		}
		if id <= 0 {
			return refreshTarget{}, false
		}
	}
	return refreshTarget{refreshRoute: route, path: path, id: id, parentID: parentID}, true
}

func readID(body []byte, field string) int64 {
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return 0
	}
	var id int64
	if json.Unmarshal(fields[field], &id) != nil {
		return 0
	}
	return id
}

func (s *Service) refreshReplica(ctx context.Context, intent Intent, target refreshTarget, revision int64, deleting bool, result *Result) {
	if revision == 0 {
		var err error
		revision, err = s.recorder.Reserve(ctx)
		if err != nil {
			result.replicaPending(err)
			return
		}
	}
	response := s.fetch(ctx, intent.AccountID, target.request(), &result.Attempts)
	if response == nil {
		result.replicaPending(nil)
		return
	}
	if response.Status == http.StatusNotFound && deleting && target.detail {
		result.refreshError(pgx.BeginFunc(ctx, s.log.pool, func(tx pgx.Tx) error {
			if err := replica.LockAccount(ctx, tx, intent.AccountID); err != nil {
				return err
			}
			return DeleteObservation(ctx, tx, intent.AccountID, target.spec, target.id, target.parentID, revision)
		}))
		return
	}
	media, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if response.Status != http.StatusOK || media != "application/json" {
		result.replicaPending(nil)
		return
	}
	if target.isParentPage() {
		result.refreshError(s.log.recordParentPage(ctx, intent.AccountID, target, revision, response.Body, deleting))
		return
	}
	if err := s.recorder.Record(ctx, intent.AccountID, target.op.ID, target.id, revision, target.params, response.Body); err != nil {
		result.replicaPending(err)
		return
	}
	if target.detail {
		s.refreshChildren(ctx, intent, target, revision, response.Body, result)
		s.refreshPostedStock(ctx, intent, target, response.Body, result)
	}
}

func (r *Result) refreshError(err error) {
	if err != nil {
		r.replicaPending(err)
	}
}
