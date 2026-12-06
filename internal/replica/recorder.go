package replica

import (
	"context"
	"net/url"
)

type Recorder interface {
	Reserve(context.Context) (int64, error)
	Record(ctx context.Context, account, operation string, id, revision int64, params url.Values, body []byte) error
}
