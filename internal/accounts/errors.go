package accounts

import "errors"

var (
	ErrNotFound      = errors.New("account not found")
	ErrNotAuthorized = errors.New("account not authorized")
	ErrTemporary     = errors.New("account temporarily unavailable")
)
