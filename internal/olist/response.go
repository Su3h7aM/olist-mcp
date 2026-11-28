package olist

import (
	"bytes"
	"net/http"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
)

var responseHeaders = append([]string{"Content-Type", "Retry-After"}, ratelimit.LimitHeaders()...)

func (res *Response) CopyPublicHeaders(header http.Header) {
	for _, name := range responseHeaders {
		if values := res.Header.Values(name); len(values) != 0 {
			header[http.CanonicalHeaderKey(name)] = values
		}
	}
}

func (res *Response) EchoesToken(token string) bool {
	return bytes.Contains(res.Body, []byte(token)) ||
		slices.ContainsFunc(responseHeaders, func(name string) bool {
			return strings.Contains(strings.Join(res.Header.Values(name), "\n"), token)
		})
}
