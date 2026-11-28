package proxy

import (
	"context"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// OrderReader answers a fully authorized request when the replica has data.
type OrderReader interface {
	Read(ctx context.Context, accountID, operation string, id int64, params url.Values) ([]byte, error)
}

// OrderRecorder records an upstream response before the mirror tags it.
type OrderRecorder interface {
	Reserve(context.Context) (int64, error)
	Record(ctx context.Context, accountID, operation string, id, revision int64, params url.Values, body []byte) error
}

func (h *Handler) readAccount(ctx context.Context, cred *policy.Credential, accountID string, target target, params url.Values, report *Report) (*olist.Response, *failure) {
	request := target.read
	request.RawQuery = params.Encode()
	id, order := orderID(target.op.ID, request.Path)
	if !order || h.orderReader == nil && h.orderRecorder == nil {
		return h.fetch(ctx, cred, accountID, request, ratelimit.LaneLive, report)
	}
	accepts := request.Header.Values("Accept")
	useJSON := len(accepts) == 0 || len(accepts) == 1 && (accepts[0] == "application/json" || accepts[0] == "*/*")
	if useJSON && h.orderReader != nil {
		body, err := h.orderReader.Read(ctx, accountID, target.op.ID, id, params)
		if err == nil && body != nil {
			return &olist.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: body}, nil
		}
	}
	var revision int64
	if useJSON && h.orderRecorder != nil {
		revision, _ = h.orderRecorder.Reserve(ctx)
	}
	res, f := h.fetch(ctx, cred, accountID, request, ratelimit.LaneReadThrough, report)
	if f == nil && revision > 0 && res.Status == http.StatusOK {
		media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
		if media == "application/json" {
			_ = h.orderRecorder.Record(ctx, accountID, target.op.ID, id, revision, params, res.Body)
		}
	}
	return res, f
}

func orderID(operation, path string) (int64, bool) {
	switch operation {
	case replica.ListOrders:
		return 0, true
	case replica.GetOrder, replica.GetOrderMarkers:
		segments := strings.Split(path, "/")
		id, err := strconv.ParseInt(segments[2], 10, 64)
		if err != nil {
			return 0, true
		}
		return id, true
	default:
		return 0, false
	}
}
