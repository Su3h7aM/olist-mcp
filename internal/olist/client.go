// Package olist is the client of the Olist API V3. It sends one authenticated
// request to the configured host. Budget, retries and token renewal belong
// to the caller.
package olist

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

var (
	// ErrTimeout reports that the request passed its time limit.
	ErrTimeout = telemetry.NewCause("olist: request timed out")
	// ErrTooLarge reports a response body above the size limit.
	ErrTooLarge = telemetry.NewCause("olist: response body is too large")
	// ErrTransport reports that the request or the response did not get through.
	ErrTransport = telemetry.NewCause("olist: transport failure")
)

// Config holds the settings of a Client.
type Config struct {
	// BaseURL is the API root, from trusted configuration only.
	BaseURL string
	// Timeout limits one request, from the dial to the end of the body.
	Timeout time.Duration
	// MaxResponseBytes limits the size of a response body after decompression.
	MaxResponseBytes int64
	// Transport sends the requests. Nil selects http.DefaultTransport.
	Transport http.RoundTripper
}

// Client sends requests to one Olist API host. It is safe for concurrent use.
type Client struct {
	base    url.URL
	timeout time.Duration
	maxBody int64
	http    http.Client
}

// New returns a client, or an error if cfg is not valid.
func New(cfg Config) (*Client, error) {
	base, err := url.Parse(cfg.BaseURL)
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") || base.User != nil {
		return nil, telemetry.NewCause("olist: BaseURL must be an HTTP URL without credentials")
	}
	if cfg.Timeout <= 0 {
		return nil, telemetry.NewCause("olist: Timeout must be positive")
	}
	if cfg.MaxResponseBytes <= 0 {
		return nil, telemetry.NewCause("olist: MaxResponseBytes must be positive")
	}
	return &Client{
		base:    *base,
		timeout: cfg.Timeout,
		maxBody: cfg.MaxResponseBytes,
		http: http.Client{
			Transport: cfg.Transport,
			// A redirect can point to a different host. Return it to the
			// caller, so that the token goes only to the configured host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Request is one request to the configured host.
type Request struct {
	// Path is the escaped path below the base URL. It starts with a slash.
	Path string
	// RawQuery is the encoded query string without the question mark.
	RawQuery string
	// Header holds more request headers. The client sets Authorization.
	Header http.Header
	// Token is the OAuth access token of the account.
	Token string
}

// Response is one response of the API.
type Response struct {
	Status int
	Header http.Header
	// Body is the complete body. It is nil when the client also returns an error.
	Body []byte
}

// Get sends one request and reads the complete response. It does not follow
// redirects, and any status is a response, not an error.
//
// The response is not nil when the status and headers arrived, also when the
// body then failed. Errors match ErrTimeout, ErrTooLarge or ErrTransport. When
// ctx ends, the error matches ctx.Err instead. Errors never contain the URL or
// the token, so the caller can log them.
func (c *Client) Get(ctx context.Context, r Request) (*Response, error) {
	return c.send(ctx, http.MethodGet, r, nil)
}

// Write sends a mutation once. A client idempotency key belongs to the Gateway
// log and must not give the HTTP transport or Olist permission to retry.
func (c *Client) Write(ctx context.Context, method string, r Request, body []byte) (*Response, error) {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return nil, telemetry.NewCause("olist: invalid write method")
	}
	r.Header = r.Header.Clone()
	r.Header.Del("Idempotency-Key")
	r.Header.Del("X-Idempotency-Key")
	return c.send(ctx, method, r, body)
}

func (c *Client) send(ctx context.Context, method string, r Request, payload []byte) (*Response, error) {
	if !strings.HasPrefix(r.Path, "/") {
		return nil, telemetry.NewCause("olist: path must start with a slash")
	}
	if r.Token == "" {
		return nil, telemetry.NewCause("olist: token is required")
	}
	target, err := c.target(r)
	if err != nil {
		return nil, err
	}

	attempt, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var bodyReader io.Reader
	if len(payload) != 0 {
		bodyReader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(attempt, method, target, bodyReader)
	if err != nil {
		return nil, telemetry.NewCause("olist: invalid request")
	}
	if r.Header != nil {
		req.Header = r.Header.Clone()
	}
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+r.Token)

	res, err := c.http.Do(req)
	if err != nil {
		return nil, failure(ctx, err)
	}
	defer res.Body.Close()
	response := &Response{Status: res.StatusCode, Header: res.Header}
	// One byte more than the limit shows that the body is too large.
	body, err := io.ReadAll(io.LimitReader(res.Body, c.maxBody+1))
	switch {
	case err != nil:
		return response, failure(ctx, err)
	case int64(len(body)) > c.maxBody:
		return response, ErrTooLarge
	}
	response.Body = body
	return response, nil
}

// target joins the base URL with the path and query of the request. The host
// always comes from the base URL.
func (c *Client) target(r Request) (string, error) {
	path, err := url.PathUnescape(r.Path)
	if err != nil {
		return "", telemetry.NewCause("olist: invalid path")
	}
	u := c.base
	u.RawPath = strings.TrimRight(c.base.EscapedPath(), "/") + r.Path
	u.Path = strings.TrimRight(c.base.Path, "/") + path
	u.RawQuery = r.RawQuery
	u.Fragment, u.RawFragment = "", ""
	return u.String(), nil
}

// failure classifies a transport error and removes the URL from it.
func failure(ctx context.Context, err error) error {
	if ended := ctx.Err(); ended != nil {
		return telemetry.WrapCause("olist", ended)
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err // the url.Error text holds the query parameters
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout() {
		return ErrTimeout
	}
	return errors.Join(ErrTransport, err)
}
