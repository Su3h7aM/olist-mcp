// Package accounts defines account identity and status.
package accounts

import (
	"errors"
	"regexp"
)

// SlugPattern is the form of a slug, without anchors, so an HTML pattern
// attribute can use it too.
const SlugPattern = `[a-z0-9_]{1,40}`

var slugPattern = regexp.MustCompile(`^` + SlugPattern + `$`)

// ValidateSlug checks the account slug format.
func ValidateSlug(slug string) error {
	if !slugPattern.MatchString(slug) {
		return errors.New("slug must contain 1 to 40 lowercase letters, digits or underscores")
	}
	return nil
}

// Status is the authorization state of an account.
type Status string

const (
	// StatusPendingAuthorization marks an account awaiting consent.
	StatusPendingAuthorization Status = "pending_authorization"
	// StatusActive marks an authorized account.
	StatusActive Status = "active"
	// StatusReauthorizationRequired marks an account that needs consent again.
	StatusReauthorizationRequired Status = "reauthorization_required"
	// StatusDisabled marks a disabled account.
	StatusDisabled Status = "disabled"
)

// Statuses returns all authorization states.
func Statuses() []Status {
	return []Status{StatusPendingAuthorization, StatusActive, StatusReauthorizationRequired, StatusDisabled}
}

// Account identifies an Olist account.
type Account struct {
	// ID is the generated account UUID.
	ID string
	// Slug is the unique account slug.
	Slug string
	// Name is the account display name.
	Name string
	// Status is the account authorization state.
	Status Status
}

// BudgetShare holds the account overrides. A zero value uses the configured default.
type BudgetShare struct {
	ReadPercent  int
	WritePercent int
}

func (s BudgetShare) Valid() bool {
	return (s.ReadPercent == 0 || ValidBudgetPercent(s.ReadPercent)) &&
		(s.WritePercent == 0 || ValidBudgetPercent(s.WritePercent))
}

func ValidBudgetPercent(percent int) bool { return percent >= 1 && percent <= 100 }

// Failure is the reason category of the last failed authorization of an
// account. It names what the operator can do next, never provider details.
type Failure string

const (
	// FailureDenied: the operator refused consent at Olist.
	FailureDenied Failure = "denied"
	// FailureClient: Olist rejected the client ID or secret.
	FailureClient Failure = "client"
	// FailureIdentity: the Olist login belongs to another company.
	FailureIdentity Failure = "identity"
	// FailureError: any other failure; a retry can succeed.
	FailureError Failure = "error"
)
