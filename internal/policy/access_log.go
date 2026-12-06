package policy

import "time"

type AccessLogEntry struct {
	ID             int64
	OccurredAt     time.Time
	RequestID      string
	CredentialID   *string
	CredentialName string
	TokenPrefix    string
	ClientIP       string
	AccountSlug    string
	OperationID    string
	Method         string
	Path           string
	QueryString    string
	FixedFilters   map[string][]string
	Status         int
	ErrorCode      string
	Attempts       int
	ReadSource     string
	ReadThroughs   int
	DurationMs     float64
	ResponseBytes  int64
}
