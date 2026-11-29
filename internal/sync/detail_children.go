package sync

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

func (s *cycle) loadChildren(ctx context.Context, account string, parentID, parentRevision int64, names []string) ([]observation, error) {
	children := make([]observation, 0, len(names))
	for _, name := range names {
		spec, ok := replica.ResourceByName(name)
		if !ok || spec.Parent != s.spec.Resource || spec.Detail.Operation == "" || spec.Detail.StoreChild == nil {
			return nil, telemetry.NewCause("invalid child collection")
		}
		revision, err := replica.ReserveRevision(ctx, s.pool)
		if err != nil {
			return nil, err
		}
		body, status, err := s.collection(ctx, account, spec.Detail.Operation, []int64{parentID}, spec.Detail.EmptyOnNoContent)
		if err != nil {
			return nil, observationFailure(err, spec.Detail.Operation, nil, parentID, nil)
		}
		if status != http.StatusOK {
			return nil, observationFailure(errUpstreamStatus, spec.Detail.Operation, &olist.Response{Status: status}, parentID, nil)
		}
		children = append(children, observation{
			resource: name, operation: spec.Detail.Operation, id: parentID, revision: revision, body: body,
			parentRevision: parentRevision, status: status,
		})
	}
	return children, nil
}

// collection reads the rows of one child collection of a parent. A route with the
// documented page parameters is read to its last page and returns one standard
// page of all rows, so its store replaces one complete collection. A route
// without them answers one complete collection, which its store decodes as it
// comes.
func (s *cycle) collection(ctx context.Context, account, operation string, ids []int64, emptyOnNoContent bool) ([]byte, int, error) {
	op, ok := catalog.ByID(operation)
	if !ok || op.Method != http.MethodGet {
		return nil, 0, telemetry.NewCause("invalid child operation")
	}
	if !paged(op) {
		res, err := s.read(ctx, account, operation, ids, nil)
		if err != nil {
			return nil, 0, err
		}
		if res.Status == http.StatusNoContent && emptyOnNoContent {
			return []byte("[]"), http.StatusOK, nil
		}
		return res.Body, res.Status, nil
	}
	items := make([]json.RawMessage, 0)
	for offset := int64(0); ; {
		res, page, err := s.readChildPage(ctx, account, operation, ids, offset, replica.DecodeChildPage)
		if err != nil {
			return nil, 0, err
		}
		if res.Status != http.StatusOK {
			return nil, res.Status, nil
		}
		items = append(items, page.Items...)
		offset += int64(len(page.Items))
		if offset >= page.Page.Total {
			body, err := json.Marshal(collectionPage{Items: items, Pagination: pagination{Limit: int64(len(items)), Total: int64(len(items))}})
			return body, http.StatusOK, err
		}
	}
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
