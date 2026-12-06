package sync

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

func (s *cycle) loadChildren(ctx context.Context, account string, parentID, parentRevision int64, names []string) ([]observation, error) {
	children := make([]observation, 0, len(names))
	for _, name := range names {
		spec, ok := replica.ResourceByName(name)
		windowed := spec.Detail.Window != nil && spec.Detail.Window.Store != nil
		if !ok || spec.Parent != s.spec.Resource || spec.Detail.Operation == "" ||
			(spec.Detail.StoreChild == nil && !windowed) {
			return nil, telemetry.NewCause("invalid child collection")
		}
		blocked, err := s.dependencyBlocked(ctx, account, name, spec.Detail.Operation)
		if err != nil {
			return nil, err
		}
		if blocked {
			continue
		}
		revision, err := replica.ReserveRevision(ctx, s.pool)
		if err != nil {
			return nil, err
		}
		params, bounds, err := s.childWindowParams(ctx, account, spec, parentID)
		if err != nil {
			return nil, err
		}
		body, status, err := s.collection(ctx, account, spec.Detail.Operation, []int64{parentID}, spec.Detail.EmptyOnNoContent, params)
		if err != nil {
			return nil, observationFailure(err, spec.Detail.Operation, nil, parentID, nil)
		}
		answer := classifyDependency(status)
		if err := s.recordDependencyAccess(ctx, account, name, spec.Detail.Operation, answer); err != nil {
			return nil, err
		}
		if answer == dependencyRefused {
			continue
		}
		if answer != dependencyLoaded {
			return nil, observationFailure(errUpstreamStatus, spec.Detail.Operation, &olist.Response{Status: status}, parentID, nil)
		}
		children = append(children, observation{
			resource: name, operation: spec.Detail.Operation, id: parentID, revision: revision, body: body,
			parentRevision: parentRevision, status: status, bounds: bounds,
		})
	}
	return children, nil
}

// collection reads the rows of one child collection of a parent. A route with the
// documented page parameters is read to its last page and returns one standard
// page of all rows, so its store replaces one complete collection. A route
// without them answers one complete collection, which its store decodes as it
// comes.
func (s *cycle) collection(ctx context.Context, account, operation string, ids []int64, emptyOnNoContent bool,
	extra url.Values) ([]byte, int, error) {
	op, ok := catalog.ByID(operation)
	if !ok || op.Method != http.MethodGet {
		return nil, 0, telemetry.NewCause("invalid child operation")
	}
	if !paged(op) {
		res, err := s.read(ctx, account, operation, ids, extra)
		if err != nil {
			return nil, 0, err
		}
		if res.Status == http.StatusNoContent && emptyOnNoContent {
			return []byte("[]"), http.StatusOK, nil
		}
		return res.Body, res.Status, nil
	}
	items := make([]json.RawMessage, 0)
	total := int64(-1)
	for offset := int64(0); ; {
		res, page, err := s.readChildPage(ctx, account, operation, ids, offset, extra, replica.DecodeChildPage)
		if err != nil {
			return nil, 0, err
		}
		if res.Status != http.StatusOK {
			return nil, res.Status, nil
		}
		// A total that moves between pages means the collection changed under
		// pagination. Only a whole collection may replace the stored rows.
		if total < 0 {
			total = page.Page.Total
		} else if page.Page.Total != total {
			return nil, 0, telemetry.NewCause("child collection changed during pagination")
		}
		items = append(items, page.Items...)
		offset += int64(len(page.Items))
		if offset >= total {
			body, err := json.Marshal(collectionPage{Items: items, Pagination: pagination{Limit: int64(len(items)), Total: int64(len(items))}})
			return body, http.StatusOK, err
		}
	}
}

// childWindowParams sets the date range of a child route that the contract
// reads in a window: the whole history until one collection completed, and the
// recent range after that. Without the range the route answers only the most
// recent records, so a row outside it could never be reconciled. It returns both
// pairs of bounds: the request, which reaches past the window, and the window,
// whose boundary days are never retired.
func (s *cycle) childWindowParams(ctx context.Context, account string, spec replica.ResourceSpec, parentID int64) (url.Values, replica.WindowRange, error) {
	if spec.Detail.Window == nil {
		return nil, replica.WindowRange{}, nil
	}
	window := *spec.Detail.Window
	var backfilled bool
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(`+window.Marker+`_revision,0) > 0 FROM `+spec.Parent.Table()+`
 WHERE account_id=$1 AND olist_id=$2`, account, parentID).Scan(&backfilled)
	if err != nil {
		return nil, replica.WindowRange{}, err
	}
	now := s.now()
	from, to := window.Request(now, backfilled)
	retireFrom, retireTo := window.Range(now, backfilled)
	params := make(url.Values)
	params.Set(window.StartParameter, from)
	params.Set(window.EndParameter, to)
	return params, replica.WindowRange{From: from, To: to, RetireFrom: retireFrom, RetireTo: retireTo}, nil
}

type pagination struct {
	Limit  int64 `json:"limit"`
	Offset int64 `json:"offset"`
	Total  int64 `json:"total"`
}

type collectionPage struct {
	Items      []json.RawMessage `json:"itens"`
	Pagination pagination        `json:"paginacao"`
}
