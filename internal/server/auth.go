package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/proxy"
)

// Bearer is the static credential of a caller. It keeps only a digest, so that
// no log or dump can show the credential.
type Bearer struct{ digest [sha256.Size]byte }

// NewBearer returns the credential for a token of visible ASCII characters.
// The error never holds the token.
func NewBearer(token string) (*Bearer, error) {
	if token == "" || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return nil, errors.New("server: a bearer token must be visible ASCII characters with no space")
	}
	return &Bearer{digest: sha256.Sum256([]byte(token))}, nil
}

// accepts reports whether the headers carry this credential, in exactly one
// Authorization header. The comparison takes the same time for every token.
func (b *Bearer) accepts(h http.Header) bool {
	values := h.Values("Authorization")
	if len(values) != 1 {
		return false
	}
	scheme, token, _ := strings.Cut(values[0], " ")
	// Digests have one length, so the comparison does not show the length of
	// the expected token.
	digest := sha256.Sum256([]byte(token))
	same := subtle.ConstantTimeCompare(digest[:], b.digest[:]) == 1
	return same && strings.EqualFold(scheme, "Bearer")
}

// requireBearer passes a request with the credential to next, without its
// Authorization header. It refuses all other requests.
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
