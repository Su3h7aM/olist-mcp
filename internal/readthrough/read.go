package readthrough

import (
	"context"
	"mime"
	"net/http"
	"net/url"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
)

type Recorder interface {
	Reserve(context.Context) (int64, error)
	Record(ctx context.Context, account, operation string, id, revision int64, params url.Values, body []byte) error
}

func Read(ctx context.Context, recorder Recorder, account, operation string, id int64, params url.Values, fetch func() (*olist.Response, error)) (response *olist.Response, fetchErr, recordErr error) {
	var revision int64
	if recorder != nil {
		revision, recordErr = recorder.Reserve(ctx)
	}
	res, err := fetch()
	if err == nil && revision > 0 && res.Status == http.StatusOK {
		media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
		if media == "application/json" {
			recordErr = recorder.Record(ctx, account, operation, id, revision, params, res.Body)
		}
	}
	return res, err, recordErr
}
