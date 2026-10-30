package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/su3h7am/olist-mcp/internal/mcpserver"
	"github.com/su3h7am/olist-mcp/internal/syncstate"
)

// filterParam maps a search filter to the query parameter Olist documents for
// each resource's list endpoint. A filter missing from a resource's map is not
// supported there, and asking for it is an error rather than a silent no-op:
// an agent that believes it filtered by tax ID but got everything would report
// wrong facts.
var filterParams = map[string]map[string]string{
	"produtos": {"name": "nome", "code": "codigo", "status": "situacao", "updated_since": "dataAlteracao"},
	"contatos": {"name": "nome", "code": "codigo", "tax_id": "cpfCnpj", "email": "email", "status": "situacao", "updated_since": "dataAtualizacao"},
	"pedidos": {"number": "numero", "name": "nomeCliente", "code": "codigoCliente", "tax_id": "cpfCnpj", "status": "situacao",
		"date_from": "dataInicial", "date_to": "dataFinal", "updated_since": "dataAtualizacao"},
}

// orderable lists the resources whose list endpoint documents orderBy.
var orderable = map[string]bool{"contatos": true, "pedidos": true}

// Search implements mcpserver.Gateway: one live list request, then, when
// details are wanted, one read per match.
func (g *Gateway) Search(ctx context.Context, account string, q mcpserver.SearchQuery) (mcpserver.SearchResult, error) {
	started := g.now()
	stored, ok := storedName(q.Resource)
	if !ok {
		return mcpserver.SearchResult{}, errors.New("unsupported resource")
	}
	q.Resource = stored
	public, ok := publicName(q.Resource)
	if !ok {
		return mcpserver.SearchResult{}, errors.New("unsupported resource")
	}
	query, err := searchQuery(q)
	if err != nil {
		return mcpserver.SearchResult{}, err
	}
	reader, ok := g.readers[account]
	if !ok {
		return mcpserver.SearchResult{}, fmt.Errorf("no Olist reader for account %q", account)
	}
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()

	raw, err := reader.Get(ctx, "/"+q.Resource, query)
	if err != nil {
		return mcpserver.SearchResult{}, g.fail(account, q.Resource, err)
	}
	var page struct {
		Items      []json.RawMessage `json:"itens"`
		Pagination *struct {
			Total int `json:"total"`
		} `json:"paginacao"`
	}
	if err := json.Unmarshal(raw, &page); err != nil || page.Items == nil || page.Pagination == nil {
		g.events.Demand(account, syncstate.DemandError, q.Resource, "unreadable list response", 0)
		return mcpserver.SearchResult{}, errors.New("Olist returned a response this server could not read")
	}

	out := mcpserver.SearchResult{Total: page.Pagination.Total, Offset: q.Offset, Items: make([]mcpserver.RecordResult, 0, len(page.Items))}
	now := g.now().UTC()
	for _, item := range page.Items {
		id, err := idOf(item)
		if err != nil {
			g.events.Demand(account, syncstate.DemandError, q.Resource, "list item without a usable id", 0)
			return mcpserver.SearchResult{}, errors.New("Olist returned a response this server could not read")
		}
		if !q.Details {
			// A list summary is not the detail shape the mirror holds, so it is
			// returned but never saved.
			out.Items = append(out.Items, mcpserver.RecordResult{ID: id, Payload: item, ObservedAt: now, Source: mcpserver.SourceOlist})
			continue
		}
		// Read-through: a stored detail answers at once without spending Olist
		// quota, the same localResult path Record uses. A miss or a broken
		// replica falls back to the live fetch below.
		if row, found, readErr := g.local.Record(ctx, account, public, id, "full"); readErr == nil && found {
			g.events.Demand(account, syncstate.DemandMirrorHit, q.Resource, "", g.now().Sub(started))
			out.Items = append(out.Items, localResult(row, g.now().UTC()))
			continue
		} else if readErr != nil {
			g.events.Demand(account, syncstate.DemandError, q.Resource, "replica read failed: "+readErr.Error(), 0)
		}
		res, err := g.fetch(ctx, account, q.Resource, id)
		if err != nil {
			err = g.fail(account, q.Resource, err)
			// What was fetched is already queued for the mirror. Give the agent
			// the partial page and say why it is short, unless nothing came.
			if len(out.Items) == 0 {
				return mcpserver.SearchResult{}, err
			}
			out.Note = fmt.Sprintf("only %d of %d matches on this page could be read: %s", len(out.Items), len(page.Items), err.Error())
			break
		}
		out.Items = append(out.Items, res)
	}
	g.events.Demand(account, syncstate.DemandLiveSearch, q.Resource, "", g.now().Sub(started))
	return out, nil
}

// searchQuery turns a SearchQuery into Olist list parameters, refusing any
// filter the resource does not document.
func searchQuery(q mcpserver.SearchQuery) (url.Values, error) {
	params, ok := filterParams[q.Resource]
	if !ok {
		return nil, errors.New("unsupported resource")
	}
	if q.Limit < 1 || q.Limit > mcpserver.MaxSearchLimit || q.Offset < 0 {
		return nil, errors.New("invalid pagination")
	}
	v := url.Values{"limit": {strconv.Itoa(q.Limit)}, "offset": {strconv.Itoa(q.Offset)}}
	f := q.Filters
	set := func(name, value string) error {
		if value == "" {
			return nil
		}
		param, ok := params[name]
		if !ok {
			return fmt.Errorf("filter %q is not supported for %s", name, q.Resource)
		}
		v.Set(param, value)
		return nil
	}
	number := ""
	if f.Number != 0 {
		number = strconv.Itoa(f.Number)
	}
	updated := f.UpdatedSince
	for _, pair := range [][2]string{
		{"name", f.Name}, {"code", f.Code}, {"tax_id", f.TaxID}, {"email", f.Email},
		{"number", number}, {"status", f.Status}, {"date_from", f.DateFrom}, {"date_to", f.DateTo},
		{"updated_since", updated},
	} {
		if err := set(pair[0], pair[1]); err != nil {
			return nil, err
		}
	}
	if q.NewestFirst {
		if !orderable[q.Resource] {
			return nil, fmt.Errorf("newest_first is not supported for %s", q.Resource)
		}
		v.Set("orderBy", "desc")
	}
	return v, nil
}
