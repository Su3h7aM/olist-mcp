package storage

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// AccessLogEntry is one row of the access_log table (D0046).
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

// AccessLogFilter filters rows returned by ListAccessLogs. A zero field does
// not filter.
type AccessLogFilter struct {
	CredentialID string
	// Anonymous selects the requests without a valid credential.
	Anonymous   bool
	AccountSlug string
	OperationID string
	// MinStatus and MaxStatus limit the status, both included.
	MinStatus, MaxStatus int
	Since, Until         time.Time
	// AfterID selects the rows logged after the row with this ID, and UpToID
	// the rows up to it.
	AfterID, UpToID int64
	// OlderThanID selects the rows that sort after the row with this ID: the
	// next page.
	OlderThanID int64
	Limit       int
}

var accessLogColumns = []string{
	"occurred_at",
	"request_id",
	"credential_id",
	"credential_name",
	"token_prefix",
	"client_ip",
	"account_slug",
	"operation_id",
	"method",
	"path",
	"query_string",
	"fixed_filters",
	"status",
	"error_code",
	"attempts",
	"read_source",
	"read_throughs",
	"duration_ms",
	"response_bytes",
}

// InsertAccessLogs writes a batch of access log rows using PostgreSQL COPY.
func (s *Store) InsertAccessLogs(ctx context.Context, entries []AccessLogEntry) error {
	if len(entries) == 0 {
		return nil
	}
	rows := make([][]any, len(entries))
	for i, e := range entries {
		rawFilters, err := marshalFilters(e.FixedFilters)
		if err != nil {
			return err
		}
		var credID any
		if e.CredentialID != nil && *e.CredentialID != "" {
			credID = *e.CredentialID
		}
		rows[i] = []any{
			e.OccurredAt,
			e.RequestID,
			credID,
			e.CredentialName,
			e.TokenPrefix,
			e.ClientIP,
			e.AccountSlug,
			e.OperationID,
			e.Method,
			e.Path,
			e.QueryString,
			rawFilters,
			e.Status,
			e.ErrorCode,
			e.Attempts,
			e.ReadSource,
			e.ReadThroughs,
			e.DurationMs,
			e.ResponseBytes,
		}
	}
	_, err := s.pool.CopyFrom(ctx, pgx.Identifier{"access_log"}, accessLogColumns, pgx.CopyFromRows(rows))
	if err != nil {
		return fmt.Errorf("insert access logs: %w", err)
	}
	return nil
}

// PurgeAccessLogs deletes rows older than before and returns the deleted count.
func (s *Store) PurgeAccessLogs(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, "DELETE FROM access_log WHERE occurred_at < $1", before)
	if err != nil {
		return 0, fmt.Errorf("purge access logs: %w", err)
	}
	return tag.RowsAffected(), nil
}

const selectAccessLogs = `SELECT id, occurred_at, request_id, credential_id::text, credential_name, token_prefix,
	client_ip, account_slug, operation_id, method, path, query_string, fixed_filters,
	status, error_code, attempts, read_source, read_throughs, duration_ms, response_bytes
	FROM access_log`

// ListAccessLogs returns access log rows matching filter, newest first. With
// AfterID the newest are the last logged ones; otherwise the latest requests.
func (s *Store) ListAccessLogs(ctx context.Context, filter AccessLogFilter) ([]AccessLogEntry, error) {
	// PostgreSQL text cannot contain invalid UTF-8 or NUL, so these searches cannot match.
	if !validPGText(filter.CredentialID, filter.AccountSlug, filter.OperationID) {
		return nil, nil
	}
	var where []string
	var args []any
	add := func(clause string, val any) {
		args = append(args, val)
		where = append(where, fmt.Sprintf(clause, len(args)))
	}
	if filter.CredentialID != "" {
		add("credential_id = $%d", filter.CredentialID)
	}
	if filter.Anonymous {
		where = append(where, "credential_id IS NULL")
	}
	if filter.AccountSlug != "" {
		add("$%d = ANY(string_to_array(account_slug, ','))", filter.AccountSlug)
	}
	if filter.OperationID != "" {
		add("operation_id = $%d", filter.OperationID)
	}
	if filter.MinStatus != 0 {
		add("status >= $%d", filter.MinStatus)
	}
	if filter.MaxStatus != 0 {
		add("status <= $%d", filter.MaxStatus)
	}
	if !filter.Since.IsZero() {
		add("occurred_at >= $%d", filter.Since)
	}
	if !filter.Until.IsZero() {
		add("occurred_at <= $%d", filter.Until)
	}
	// Ordering by ID reads only the new rows through the primary key, also
	// when none of them matches.
	order := "occurred_at DESC, id DESC"
	if filter.AfterID != 0 {
		add("id > $%d", filter.AfterID)
		order = "id DESC"
	}
	if filter.UpToID != 0 {
		add("id <= $%d", filter.UpToID)
	}
	if filter.OlderThanID != 0 {
		add("(occurred_at, id) < (SELECT occurred_at, id FROM access_log WHERE id = $%d)", filter.OlderThanID)
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	args = append(args, limit)
	query := selectAccessLogs
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += fmt.Sprintf(" ORDER BY %s LIMIT $%d", order, len(args))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list access logs: %w", err)
	}
	result, err := pgx.CollectRows(rows, scanAccessLog)
	if isInvalidUUID(err) {
		// No credential has an ID that is not a UUID.
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list access logs: %w", err)
	}
	return result, nil
}

// OlistDenials returns the most recent observed 403 per operation for an
// account. A local refusal or a replay sends no request to Olist. A row for
// several accounts does not identify the account that Olist refused.
func (s *Store) OlistDenials(ctx context.Context, account string) (map[string]time.Time, error) {
	rows, err := s.pool.Query(ctx, `SELECT operation_id, max(occurred_at) FROM access_log
		WHERE account_slug = $1 AND status = 403 AND attempts > 0 AND operation_id <> ''
		GROUP BY operation_id`, account)
	if err != nil {
		return nil, fmt.Errorf("list Olist denials: %w", err)
	}
	defer rows.Close()
	denials := make(map[string]time.Time)
	for rows.Next() {
		var operation string
		var when time.Time
		if err := rows.Scan(&operation, &when); err != nil {
			return nil, fmt.Errorf("scan Olist denial: %w", err)
		}
		denials[operation] = when
	}
	return denials, rows.Err()
}

// AccessLog returns one row of the access log. The error is ErrNotFound when
// there is none, for example after the retention purge.
func (s *Store) AccessLog(ctx context.Context, id int64) (AccessLogEntry, error) {
	rows, err := s.pool.Query(ctx, selectAccessLogs+" WHERE id = $1", id)
	if err != nil {
		return AccessLogEntry{}, fmt.Errorf("read access log: %w", err)
	}
	entry, err := pgx.CollectExactlyOneRow(rows, scanAccessLog)
	if err != nil {
		return AccessLogEntry{}, noRows(err)
	}
	return entry, nil
}

// LatestAccessLogID returns the ID of the last logged row, or 0.
func (s *Store) LatestAccessLogID(ctx context.Context) (int64, error) {
	var id int64
	if err := s.pool.QueryRow(ctx, "SELECT COALESCE(max(id), 0) FROM access_log").Scan(&id); err != nil {
		return 0, fmt.Errorf("read latest access log: %w", err)
	}
	return id, nil
}

func scanAccessLog(row pgx.CollectableRow) (AccessLogEntry, error) {
	var e AccessLogEntry
	var rawFilters []byte
	if err := row.Scan(
		&e.ID, &e.OccurredAt, &e.RequestID, &e.CredentialID, &e.CredentialName, &e.TokenPrefix,
		&e.ClientIP, &e.AccountSlug, &e.OperationID, &e.Method, &e.Path, &e.QueryString, &rawFilters,
		&e.Status, &e.ErrorCode, &e.Attempts, &e.ReadSource, &e.ReadThroughs, &e.DurationMs, &e.ResponseBytes,
	); err != nil {
		return AccessLogEntry{}, err
	}
	return e, unmarshalFilters(rawFilters, &e.FixedFilters)
}

// Usage summarizes the requests of one credential or account.
type Usage struct {
	// ID is the credential ID or the account slug; empty for the requests
	// without a valid credential.
	ID, Name                      string
	Requests, Errors, RateLimited int64
}

// usageCounts counts requests, errors (status 400 and up) and refusals by a
// rate limit (429).
const usageCounts = "count(*), count(*) FILTER (WHERE l.status >= 400), count(*) FILTER (WHERE l.status = 429)"

// UsageByCredential summarizes the requests since a time per credential, the
// busiest first.
func (s *Store) UsageByCredential(ctx context.Context, since time.Time) ([]Usage, error) {
	return s.usage(ctx, `SELECT COALESCE(c.id::text, ''), COALESCE(c.name, ''), `+usageCounts+`
		FROM access_log l LEFT JOIN credentials c ON c.id = l.credential_id
		WHERE l.occurred_at >= $1 GROUP BY c.id, c.name ORDER BY count(*) DESC, c.name, c.id`, since)
}

// UsageByAccount summarizes the requests since a time per account, the busiest
// first. A request over several accounts counts for each of them.
func (s *Store) UsageByAccount(ctx context.Context, since time.Time) ([]Usage, error) {
	return s.usage(ctx, `SELECT a.slug, a.name, `+usageCounts+`
		FROM access_log l JOIN accounts a ON a.slug = ANY(string_to_array(l.account_slug, ','))
		WHERE l.occurred_at >= $1 GROUP BY a.slug, a.name ORDER BY count(*) DESC, a.name, a.slug`, since)
}

func (s *Store) usage(ctx context.Context, query string, since time.Time) ([]Usage, error) {
	rows, err := s.pool.Query(ctx, query, since)
	if err != nil {
		return nil, fmt.Errorf("summarize usage: %w", err)
	}
	result, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Usage])
	if err != nil {
		return nil, fmt.Errorf("summarize usage: %w", err)
	}
	return result, nil
}
