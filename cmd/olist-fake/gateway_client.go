package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/proxy"
)

// The sandbox pod publishes both services on its own loopback.
const (
	gatewayURL = "http://127.0.0.1:8080"
	fakeURL    = "http://127.0.0.1:8788"
)

const maxResponseBytes = 16 << 20

// gatewayClient calls the HTTP mirror for one account.
type gatewayClient struct {
	client         *http.Client
	token, account string
}

type gatewayRequest struct {
	method, path     string
	query            url.Values
	key, contentType string
	body             []byte
}

type gatewayResponse struct {
	status int
	header http.Header
	body   []byte
}

// send makes one attempt. A write replay sends the same request again.
func (c gatewayClient) send(ctx context.Context, input gatewayRequest) (gatewayResponse, error) {
	query := maps.Clone(input.query)
	if query == nil {
		query = url.Values{}
	}
	query.Set("contas", c.account)
	endpoint := gatewayURL + proxy.PathPrefix + strings.TrimPrefix(input.path, "/") + "?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, input.method, endpoint, bytes.NewReader(input.body))
	if err != nil {
		return gatewayResponse{}, errors.New("cannot build the Gateway request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if input.key != "" {
		req.Header.Set("Idempotency-Key", input.key)
	}
	if len(input.body) != 0 {
		req.Header.Set("Content-Type", input.contentType)
	}
	res, err := c.client.Do(req)
	if err != nil {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return gatewayResponse{}, errors.New("sandbox check deadline expired")
		case errors.Is(err, context.DeadlineExceeded):
			return gatewayResponse{}, errors.New("Gateway request timed out")
		}
		return gatewayResponse{}, errors.New("Gateway transport failed")
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return gatewayResponse{}, errors.New("cannot read the Gateway response")
	}
	return gatewayResponse{status: res.StatusCode, header: res.Header, body: body}, nil
}

// get reads a mirror route and waits out a short request limit.
func (c gatewayClient) get(ctx context.Context, path string, query url.Values) (gatewayResponse, error) {
	for attempt := 0; ; attempt++ {
		res, err := c.send(ctx, gatewayRequest{method: http.MethodGet, path: path, query: query})
		if err != nil || attempt >= 2 || !slices.Contains([]int{http.StatusTooManyRequests, http.StatusServiceUnavailable}, res.status) {
			return res, err
		}
		seconds, _ := strconv.Atoi(res.header.Get("Retry-After"))
		wait := time.NewTimer(time.Duration(max(2, min(seconds, 10))) * time.Second)
		select {
		case <-ctx.Done():
			wait.Stop()
			return gatewayResponse{}, errors.New("sandbox check deadline expired")
		case <-wait.C:
		}
	}
}

// problem describes a refused request. It prints only the fixed Gateway code,
// never a response body.
func (r gatewayResponse) problem(action string) error {
	var refusal struct{ Error struct{ Code string } }
	if json.Unmarshal(r.body, &refusal) != nil || refusal.Error.Code == "" {
		return fmt.Errorf("%s returned HTTP %d", action, r.status)
	}
	return fmt.Errorf("%s returned HTTP %d (%s)", action, r.status, publicCode(refusal.Error.Code))
}

func publicCode(code string) string {
	if code == "" || len(code) > 64 || strings.ContainsFunc(code, func(r rune) bool { return r != '_' && (r < 'a' || r > 'z') }) {
		return "an unspecified error"
	}
	return code
}

func localHTTP() *http.Client {
	return &http.Client{
		Transport:     &http.Transport{Proxy: nil},
		Timeout:       70 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
