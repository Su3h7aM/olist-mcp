package proxy

import (
	"context"

	"github.com/Su3h7aM/olist-mcp/internal/policy"
)

type credentialKey struct{}

// WithCredential attaches an authenticated credential to ctx.
func WithCredential(ctx context.Context, cred *policy.Credential) context.Context {
	return context.WithValue(ctx, credentialKey{}, cred)
}

// CredentialFromContext returns the credential attached to ctx, if any.
func CredentialFromContext(ctx context.Context) (*policy.Credential, bool) {
	cred, ok := ctx.Value(credentialKey{}).(*policy.Credential)
	return cred, ok && cred != nil
}
