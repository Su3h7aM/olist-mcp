// Package accounts defines account identity and status.
package accounts

import (
	"errors"
	"regexp"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)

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
