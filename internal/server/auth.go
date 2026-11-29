package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
)

// ErrCredentialNotFound is returned by Authenticator when a bearer token is
// unknown or revoked.
var ErrCredentialNotFound = errors.New("server: credential not found")

// Authenticator resolves a SHA-256 bearer token digest to an active caller
// credential. It returns ErrCredentialNotFound for unknown or revoked tokens.
type Authenticator interface {
	Authenticate(ctx context.Context, tokenHash [sha256.Size]byte) (*policy.Credential, error)
}

// Bearer is the static credential of a caller (used for /metrics). It keeps
// only a digest, so that no log or dump can show the credential.
type Bearer struct{ digest [sha256.Size]byte }

// NewBearer returns the credential for a token of visible ASCII characters.
// The error never holds the token.
func NewBearer(token string) (*Bearer, error) {
	if !validToken(token) {
		return nil, errors.New("server: a bearer token must be visible ASCII characters with no space")
	}
	return &Bearer{digest: policy.HashToken(token)}, nil
}

func validToken(token string) bool {
	return token != "" && !strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' })
}

func extractBearer(h http.Header) (string, bool) {
	values := h.Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	scheme, token, found := strings.Cut(values[0], " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || !validToken(token) {
		return "", false
	}
	return token, true
}

// accepts reports whether the headers carry this credential, in exactly one
// Authorization header. The comparison takes the same time for every token.
func (b *Bearer) accepts(h http.Header) bool {
	token, ok := extractBearer(h)
	if !ok {
		return false
	}
	// Digests have one length, so the comparison does not show the length of
	// the expected token.
	digest := policy.HashToken(token)
	return subtle.ConstantTimeCompare(digest[:], b.digest[:]) == 1
}

// requireBearer passes a request with the static credential to next, without
// its Authorization header. It refuses all other requests.
func requireBearer(b *Bearer, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !b.accepts(r.Header) {
			Report(r.Context(), proxy.WriteUnauthorized(w))
			return
		}
		r = r.Clone(r.Context())
		r.Header.Del("Authorization")
		next.ServeHTTP(w, r)
	})
}

// requireCredential authenticates a caller credential by its SHA-256 hash,
// removes the Authorization header, and puts the credential in the request
// context (D0041). Unknown or revoked tokens receive 401.
func requireCredential(auth Authenticator, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token, ok := extractBearer(r.Header)
		if !ok {
			Report(r.Context(), proxy.WriteUnauthorized(w))
			return
		}
		prefix := policy.ExtractTokenPrefix(token)
		cred, err := auth.Authenticate(r.Context(), policy.HashToken(token))
		if errors.Is(err, ErrCredentialNotFound) || (err == nil && cred == nil) {
			recordFailedAuth(r.Context(), prefix)
			Report(r.Context(), proxy.WriteUnauthorized(w))
			return
		}
		if err != nil {
			recordFailedAuth(r.Context(), prefix)
			failed := proxy.WriteInternalError(w)
			failed.Cause = err
			Report(r.Context(), failed)
			return
		}
		recordCredential(r.Context(), cred)
		r = r.Clone(proxy.WithCredential(r.Context(), cred))
		r.Header.Del("Authorization")
		next.ServeHTTP(w, r)
	})
}
