package writes

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

type OrderRecorder interface {
	Record(ctx context.Context, accountID, operation string, id, revision int64, params url.Values, body []byte) error
}

func (s *Service) refreshOrder(ctx context.Context, accountID string, id, revision int64, result *Result) {
	if revision <= 0 {
		return
	}
	detail := s.fetch(ctx, accountID, olist.Request{Path: "/pedidos/" + strconv.FormatInt(id, 10)}, &result.Attempts)
	if detail == nil || detail.Status != http.StatusOK {
		result.replicaPending(nil)
		return
	}
	media, _, _ := mime.ParseMediaType(detail.Header.Get("Content-Type"))
	if media != "application/json" {
		result.replicaPending(nil)
		return
	}
	if err := s.recorder.Record(ctx, accountID, replica.GetOrder, id, revision, nil, detail.Body); err != nil {
		result.replicaPending(err)
	}
}

func (r *Result) replicaPending(err error) {
	if r.Warning == "" {
		r.Warning, r.Cause = "write_replica_pending", err
	}
}

func writtenOrderID(path, operation string, body []byte) int64 {
	if path == "/pedidos" || operation == "GerarVendaDoOrcamentoAction" {
		var response struct{ ID int64 }
		if json.Unmarshal(body, &response) == nil {
			return response.ID
		}
		return 0
	}
	resource, id := olist.ResourceID(path)
	if resource == "pedidos" {
		return id
	}
	return 0
}

// lookupUncertain records a read of a known target for operator review.
// Its existence or current state cannot establish whether this write ran.
func (s *Service) lookupUncertain(ctx context.Context, intent Intent, result *Result) {
	resource, id := olist.ResourceID(intent.Path)
	if id <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	path := "/" + resource + "/" + strconv.FormatInt(id, 10)
	observed := s.fetch(ctx, intent.AccountID, olist.Request{Path: path}, &result.Attempts)
	if observed != nil {
		_ = s.log.RecordLookup(ctx, intent.Key, observed.Status)
	}
}
