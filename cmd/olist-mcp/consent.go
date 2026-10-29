package main

import (
	"context"
	"errors"

	"github.com/su3h7am/olist-mcp/internal/authrequests"
	"github.com/su3h7am/olist-mcp/internal/clientregistry"
)

// consentAdapter connects the consent page to the request store. The page needs
// three small reads and writes, while the store speaks in codes and grants, so
// the translation lives here instead of widening either package's API.
type consentAdapter struct {
	store  *authrequests.Store
	client *clientregistry.Registry
}

// Approve records the owner's approval and returns the single-use code.
func (a consentAdapter) Approve(ctx context.Context, requestID, owner string, accounts []string) (string, error) {
	// Approving a request is also the owner approving the client that asked for
	// it. Registration alone grants nothing, and this is the only place a client
	// becomes approved, so an unapproved client can never receive a token.
	req, err := a.store.Describe(ctx, requestID)
	if err != nil {
		return "", err
	}
	if err = a.client.Approve(ctx, req.ClientID); err != nil {
		return "", err
	}
	code, err := a.store.Approve(ctx, requestID, owner, accounts)
	if err != nil {
		return "", err
	}
	return code, nil
}

// Deny discards the request.
func (a consentAdapter) Deny(ctx context.Context, requestID string) error {
	return a.store.Deny(ctx, requestID)
}

// Redirect returns the client's redirect URI and the state it sent, which the
// page appends to the approval redirect.
func (a consentAdapter) Redirect(ctx context.Context, requestID string) (string, string, error) {
	req, err := a.store.Describe(ctx, requestID)
	if err != nil {
		return "", "", err
	}
	if req.RedirectURI == "" {
		return "", "", errors.New("authorization request has no redirect URI")
	}
	return req.RedirectURI, req.State, nil
}
