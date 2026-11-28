package sync

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

var dependencyDetails = map[string]string{
	"contato":           "ObterContatoAction",
	"produto":           "ObterProdutoAction",
	"deposito":          "ObterDepositoAction",
	"forma_envio":       "ObterFormaEnvioAction",
	"forma_recebimento": "ObterFormaRecebimentoAction",
	"intermediador":     "ObterIntermediadorAction",
	"lista_preco":       "ObterListaDePrecosAction",
	"nota_fiscal":       "ObterNotaFiscalAction",
}

var referenceUpdates = []struct{ resource, operation, filter string }{
	{"contato", "ListarContatosAction", "dataAtualizacao"},
	{"produto", "ListarProdutosAction", "dataAlteracao"},
}

func (s *Orders) refreshReferences(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time) error {
	if state.Reference >= len(referenceUpdates) {
		return s.finish(ctx, work, state, now)
	}
	source := referenceUpdates[state.Reference]
	if len(state.ReferenceIDs) > 0 {
		id := state.ReferenceIDs[0]
		state.ReferenceIDs = state.ReferenceIDs[1:]
		dep := replica.Dependency{Resource: source.resource, ID: id}
		record, err := s.reference(ctx, work.AccountID, dep, dependencyDetails[dep.Resource])
		if err != nil {
			return err
		}
		return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
			if record == nil {
				return nil
			}
			_, err := replica.StoreReference(ctx, tx, work.AccountID, record.resource, record.revision, record.body, true)
			return err
		})
	}
	if state.ReferenceEnd {
		state.Reference++
		state.Offset, state.ReferenceEnd = 0, false
		return save(work, state, now, nil)
	}
	params := url.Values{"limit": {strconv.Itoa(PageSize)}, "offset": {strconv.FormatInt(state.Offset, 10)}, source.filter: {state.Watermark.Add(-updateOverlap).Format(time.DateOnly)}}
	res, err := s.read(ctx, work.AccountID, source.operation, 0, params)
	if err != nil {
		return err
	}
	if res.Status == http.StatusForbidden || res.Status == http.StatusNotFound {
		state.ReferenceEnd = true
		return save(work, state, now, nil)
	}
	if res.Status != http.StatusOK {
		return fmt.Errorf("%s list status %d", source.resource, res.Status)
	}
	page, err := replica.DecodeListPage(res.Body, PageSize, state.Offset)
	if err != nil {
		return err
	}
	if state.Offset != 0 && state.Total != page.Page.Total {
		return replica.ErrOrderSweepChanged
	}
	for _, body := range page.Items {
		dep := replica.Dependency{Resource: source.resource, ID: replica.ReferenceID(body)}
		if dep.ID <= 0 {
			return fmt.Errorf("invalid %s identity", source.resource)
		}
		known, err := replica.ReferenceExists(ctx, s.pool, work.AccountID, dep)
		if err != nil {
			return err
		}
		if known {
			state.ReferenceIDs = append(state.ReferenceIDs, dep.ID)
		}
	}
	state.Offset += int64(len(page.Items))
	state.Total = page.Page.Total
	state.ReferenceEnd = state.Offset >= state.Total
	return save(work, state, now, nil)
}

type observation struct {
	resource string
	revision int64
	body     []byte
}

func (s *Orders) dependencies(ctx context.Context, account string, order []byte) ([]observation, error) {
	dependencies, err := replica.OrderDependencies(order)
	if err != nil {
		return nil, err
	}
	var records []observation
	for _, dep := range dependencies {
		operation := dependencyDetails[dep.Resource]
		if operation == "" {
			continue
		}
		loaded, err := replica.ReferenceLoaded(ctx, s.pool, account, dep)
		if err != nil {
			return nil, err
		}
		if loaded {
			continue
		}
		record, err := s.reference(ctx, account, dep, operation)
		if err != nil {
			return nil, err
		}
		if record != nil {
			records = append(records, *record)
		}
	}
	return records, nil
}

func (s *Orders) reference(ctx context.Context, account string, dep replica.Dependency, operation string) (*observation, error) {
	revision, err := replica.ReserveOrderRevision(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	res, err := s.read(ctx, account, operation, dep.ID, nil)
	if err != nil {
		return nil, err
	}
	switch res.Status {
	case http.StatusForbidden, http.StatusNotFound:
		// An order grant from Olist can expose an embedded ref without letting the
		// Gateway open the referenced resource on its own.
		return nil, nil
	case http.StatusOK:
		if replica.ReferenceID(res.Body) != dep.ID {
			return nil, fmt.Errorf("%s detail has the wrong ID", dep.Resource)
		}
		return &observation{dep.Resource, revision, res.Body}, nil
	default:
		return nil, fmt.Errorf("%s detail status %d", dep.Resource, res.Status)
	}
}
