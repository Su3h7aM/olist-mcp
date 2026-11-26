package proxy

import "github.com/Su3h7aM/olist-mcp/internal/retry"

// RetryPolicy bounds the retries of failures that can pass: a limit response, a
// 5xx status and a transport error or timeout. A Retry-After that is longer
// than the backoff still applies.
type RetryPolicy = retry.Policy
