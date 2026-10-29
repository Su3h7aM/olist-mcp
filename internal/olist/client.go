// Package olist provides a bounded, read-only client for the Olist ERP API.
package olist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const BaseURL = "https://api.tiny.com.br/public-api/v3"
const maxResponse = 8 << 20

// Quota is one response's read-budget report: the parsed X-RateLimit-Limit,
// X-RateLimit-Remaining and X-RateLimit-Reset headers with when the response
// arrived. The limit counts requests, not records, and is shared with every
// other app on the account.
type Quota struct {
	// Limit is the account's requests per minute.
	Limit int
	// Remaining is the requests left in the current window.
	Remaining int
	// ResetSeconds is the seconds until the fixed window resets.
	ResetSeconds int
	// At is when the response arrived.
	At time.Time
}

type Client struct {
	base    *url.URL
	http    *http.Client
	token   func(context.Context) (string, error)
	onQuota func(Quota)
}
type HTTPError struct {
	StatusCode int
	RetryAfter string
	// RateLimitReset is Olist's X-RateLimit-Reset header: seconds until the
	// account's per-minute quota refills. Empty when absent.
	RateLimitReset string
}

func (e *HTTPError) Error() string { return fmt.Sprintf("olist API returned HTTP %d", e.StatusCode) }

// NewClient takes an account-specific token provider. Tokens are never stored in URLs or errors.
func NewClient(base string, token func(context.Context) (string, error)) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u == nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"))) || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid API base URL")
	}
	if token == nil {
		return nil, errors.New("token provider required")
	}
	return &Client{base: u, token: token, http: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// OnQuota registers a callback for every response's quota headers, on success
// and on error alike. Responses missing or misreporting the headers produce
// no report. It must be set before use; nil (the default) reports nothing.
func (c *Client) OnQuota(fn func(Quota)) { c.onQuota = fn }

// parseQuota reads the rate-limit headers of one response. Missing,
// unreadable or out-of-range headers produce no report: a zero remaining or
// reset is a valid report, a zero or negative limit is not.
func parseQuota(h http.Header, at time.Time) (Quota, bool) {
	limit, err := strconv.Atoi(strings.TrimSpace(h.Get("X-RateLimit-Limit")))
	if err != nil || limit <= 0 {
		return Quota{}, false
	}
	remaining, err := strconv.Atoi(strings.TrimSpace(h.Get("X-RateLimit-Remaining")))
	if err != nil || remaining < 0 {
		return Quota{}, false
	}
	reset, err := strconv.Atoi(strings.TrimSpace(h.Get("X-RateLimit-Reset")))
	if err != nil || reset < 0 {
		return Quota{}, false
	}
	return Quota{Limit: limit, Remaining: remaining, ResetSeconds: reset, At: at}, true
}

// Get retrieves a JSON API response; path must be an absolute API path with no query.
func (c *Client) Get(ctx context.Context, path string, query url.Values) (json.RawMessage, error) {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "?#\\") {
		return nil, errors.New("invalid API path")
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." || part == "." {
			return nil, errors.New("invalid API path")
		}
	}
	u := *c.base
	u.Path = strings.TrimRight(c.base.Path, "/") + path
	u.RawPath = ""
	u.RawQuery = query.Encode()
	token, err := c.token(ctx)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errors.New("empty access token")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("olist request failed: %w", err)
	}
	defer resp.Body.Close()
	if c.onQuota != nil {
		if q, ok := parseQuota(resp.Header, time.Now()); ok {
			c.onQuota(q)
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &HTTPError{StatusCode: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After"), RateLimitReset: resp.Header.Get("X-RateLimit-Reset")}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxResponse {
		return nil, errors.New("olist response exceeds size limit")
	}
	if !json.Valid(b) {
		return nil, errors.New("olist returned invalid JSON")
	}
	return json.RawMessage(b), nil
}
