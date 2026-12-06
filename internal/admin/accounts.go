package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/oauth"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

type AccountStore interface {
	AccountSummaries(context.Context) ([]storage.AccountSummary, error)
	AddAccount(context.Context, string, string, string, []byte, storage.AuditEvent) (accounts.Account, error)
	RenameAccount(context.Context, string, string, storage.AuditEvent) error
	UpdateBudgetSchedule(context.Context, string, *accounts.Schedule, storage.AuditEvent) (string, error)
	DisableAccount(context.Context, string, storage.AuditEvent) error
	EnableAccount(context.Context, string, storage.AuditEvent) error
	UpdateClientCredentials(context.Context, string, string, []byte, storage.AuditEvent) error
	DeleteAccount(context.Context, string, storage.AuditEvent) error
	RecordAuthorizationFailure(context.Context, string, accounts.Failure, storage.AuditEvent) error
	Audit(context.Context, storage.AuditEvent) error
}

// ErrAccountAuthorized refuses to delete an account that was authorized once.
var ErrAccountAuthorized = storage.ErrAccountAuthorized

type Authorization interface {
	AuthorizeFor(context.Context, string, *storage.AuthorizationActor) (string, error)
	CompleteAuthorization(context.Context, url.Values, []byte, netip.Addr) oauth.AuthorizationResult
}

type Accounts struct {
	store AccountStore
	oauth Authorization
}

type Actor struct {
	ID       string
	ClientIP netip.Addr
}

func (actor Actor) audit(action string) storage.AuditEvent {
	return storage.AuditEvent{ActorID: actor.ID, Action: action, ClientIP: actor.ClientIP}
}

// FormError is a validation error to show to the operator. Field names the
// form field at fault, with the same name as in the form.
type FormError struct {
	Field   string
	Message string
}

func (err FormError) Error() string { return err.Message }

// FormErrors contains field errors in the order of the form.
type FormErrors []FormError

func (fields FormErrors) Error() string {
	if len(fields) == 0 {
		return ""
	}
	return errors.Join(fields.Unwrap()...).Error()
}

func (fields FormErrors) Unwrap() []error {
	result := make([]error, len(fields))
	for index, field := range fields {
		result[index] = field
	}
	return result
}

func collectFormErrors(results ...error) error {
	var fields FormErrors
	for _, err := range results {
		if err == nil {
			continue
		}
		var many FormErrors
		var field FormError
		switch {
		case errors.As(err, &many):
			fields = append(fields, many...)
		case errors.As(err, &field):
			fields = append(fields, field)
		default:
			return err
		}
	}
	switch len(fields) {
	case 0:
		return nil
	case 1:
		return fields[0]
	default:
		return fields
	}
}

func NewAccounts(store AccountStore, oauth Authorization) *Accounts {
	return &Accounts{store: store, oauth: oauth}
}

func (a *Accounts) List(ctx context.Context) ([]storage.AccountSummary, error) {
	return a.store.AccountSummaries(ctx)
}

func (a *Accounts) Add(ctx context.Context, actor Actor, slug, name, clientID string, clientSecret []byte) error {
	name, nameErr := accountName(name)
	clientID, clientIDErr := validClientID(clientID)
	if err := collectFormErrors(nameErr, validateNewSlug(slug), clientIDErr, validSecret(clientSecret, true)); err != nil {
		return err
	}
	_, err := a.store.AddAccount(ctx, slug, name, clientID, clientSecret, actor.audit("account.add"))
	if errors.Is(err, storage.ErrSlugExists) {
		return FormError{"slug", "An account already uses this ID."}
	}
	return err
}

func (a *Accounts) Rename(ctx context.Context, actor Actor, slug, name string) error {
	name, nameErr := accountName(name)
	if err := collectFormErrors(nameErr, validateSlug(slug)); err != nil {
		return err
	}
	return a.store.RenameAccount(ctx, slug, name, actor.audit("account.rename"))
}

// EditCredentials replaces the client ID and secret of an account, for
// example after a typo made the authorization fail. An empty secret keeps the
// stored one. The operator authorizes the account again next.
func (a *Accounts) EditCredentials(ctx context.Context, actor Actor, slug, clientID string, clientSecret []byte) error {
	clientID, clientIDErr := validClientID(clientID)
	if err := collectFormErrors(clientIDErr, validSecret(clientSecret, false), validateSlug(slug)); err != nil {
		return err
	}
	return a.store.UpdateClientCredentials(ctx, slug, clientID, clientSecret, actor.audit("account.credentials"))
}

// Delete removes an account that was never authorized. The error is
// ErrAccountAuthorized for an account that was authorized once.
func (a *Accounts) Delete(ctx context.Context, actor Actor, slug string) error {
	return a.change(ctx, actor, slug, "account.delete", a.store.DeleteAccount)
}

func (a *Accounts) Disable(ctx context.Context, actor Actor, slug string) error {
	return a.change(ctx, actor, slug, "account.disable", a.store.DisableAccount)
}

// Enable takes a disabled account back into use. The error is
// storage.ErrNotFound when no disabled account has the slug.
func (a *Accounts) Enable(ctx context.Context, actor Actor, slug string) error {
	return a.change(ctx, actor, slug, "account.enable", a.store.EnableAccount)
}

// change writes an audited change of one account that takes no other value.
func (a *Accounts) change(ctx context.Context, actor Actor, slug, action string, write func(context.Context, string, storage.AuditEvent) error) error {
	if err := validateSlug(slug); err != nil {
		return err
	}
	return write(ctx, slug, actor.audit(action))
}

func (a *Accounts) Authorize(ctx context.Context, actor Actor, sessionToken, slug string) (string, string, error) {
	if err := validateSlug(slug); err != nil {
		return "", "", err
	}
	if sessionToken == "" || actor.ID == "" {
		return "", "", ErrSession
	}
	nonce := rand.Text()
	nonceHash := sha256.Sum256([]byte(nonce))
	target, err := a.oauth.AuthorizeFor(ctx, slug, &storage.AuthorizationActor{
		SessionHash:      sessionHash(sessionToken),
		BrowserNonceHash: nonceHash[:],
		Event:            actor.audit("account.authorize_start"),
	})
	if err != nil {
		return "", "", err
	}
	return target, nonce, nil
}

func (a *Accounts) Complete(ctx context.Context, values url.Values, browserNonce string, ip netip.Addr) (oauth.AuthorizationResult, error) {
	if browserNonce == "" {
		return oauth.AuthorizationResult{Status: http.StatusBadRequest, Message: "Invalid or expired authorization state"}, nil
	}
	nonceHash := sha256.Sum256([]byte(browserNonce))
	result := a.oauth.CompleteAuthorization(ctx, values, nonceHash[:], ip)
	if result.Status == http.StatusOK || result.AccountID == "" {
		return result, nil
	}
	event := Actor{ID: result.ActorID, ClientIP: ip}.audit("account.authorize_failed")
	failure := result.Failure
	if failure == "" {
		failure = accounts.FailureError
	}
	return result, a.store.RecordAuthorizationFailure(ctx, result.AccountID, failure, event)
}

func validateSlug(slug string) error {
	if err := accounts.ValidateSlug(slug); err != nil {
		return FormError{"slug", SlugRule}
	}
	return nil
}

// reservedSlug names the routes that refresh the dashboard lists, next to the
// routes of one account.
const reservedSlug = "live"

// validateNewSlug is validateSlug for an account that does not exist yet.
func validateNewSlug(slug string) error {
	if slug == reservedSlug {
		return FormError{"slug", "The dashboard uses this ID. Enter another one."}
	}
	return validateSlug(slug)
}

// MaxNameLength is the longest account name, in characters.
const MaxNameLength = 256

const maxClientIDLength = 1024

func accountName(name string) (string, error) {
	return formText("name", name, MaxNameLength, MissingName)
}

func validClientID(clientID string) (string, error) {
	return formText("client_id", clientID, maxClientIDLength, MissingClientID)
}

func validSecret(clientSecret []byte, required bool) error {
	if required && len(clientSecret) == 0 {
		return FormError{"client_secret", MissingSecret}
	}
	if len(clientSecret) > 65536 || !utf8.Valid(clientSecret) {
		return FormError{"client_secret", "This client secret is not valid."}
	}
	return nil
}

// formText trims a text field and checks its length in characters.
func formText(field, value string, limit int, missing string) (string, error) {
	value = strings.TrimSpace(value)
	switch {
	case value == "":
		return "", FormError{field, missing}
	case !utf8.ValidString(value) || strings.ContainsRune(value, 0):
		return "", FormError{field, "Remove the characters that are not valid."}
	case utf8.RuneCountInString(value) > limit:
		return "", FormError{field, "Use at most " + strconv.Itoa(limit) + " characters."}
	}
	return value, nil
}

// Messages for an empty required field.
const (
	MissingName     = "Enter an account name."
	MissingClientID = "Enter the client ID."
	MissingSecret   = "Enter the client secret."
)

// SlugRule says what an account ID may contain. Forms show it as the hint
// and as the error, so the two always agree.
const SlugRule = "Use 1 to 40 lowercase letters, digits or underscores."
