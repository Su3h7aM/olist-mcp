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
	DurationMs     float64
	ResponseBytes  int64
}

// AccessLogFilter filters rows returned by ListAccessLogs.
type AccessLogFilter struct {
	CredentialID string
	AccountSlug  string
	OperationID  string
	Status       int
	Since        time.Time
	Until        time.Time
	Limit        int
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

// ListAccessLogs returns access log rows matching filter, newest first.
func (s *Store) ListAccessLogs(ctx context.Context, filter AccessLogFilter) ([]AccessLogEntry, error) {
	var where []string
	var args []any
	add := func(clause string, val any) {
		args = append(args, val)
		where = append(where, fmt.Sprintf(clause, len(args)))
	}
	if filter.CredentialID != "" {
		add("credential_id = $%d", filter.CredentialID)
	}
	if filter.AccountSlug != "" {
		add("$%d = ANY(string_to_array(account_slug, ','))", filter.AccountSlug)
	}
	if filter.OperationID != "" {
		add("operation_id = $%d", filter.OperationID)
	}
	if filter.Status != 0 {
		add("status = $%d", filter.Status)
	}
	if !filter.Since.IsZero() {
		add("occurred_at >= $%d", filter.Since)
	}
	if !filter.Until.IsZero() {
		add("occurred_at <= $%d", filter.Until)
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	args = append(args, limit)
	query := `SELECT id, occurred_at, request_id, credential_id::text, credential_name, token_prefix,
		client_ip, account_slug, operation_id, method, path, query_string, fixed_filters,
		status, error_code, attempts, duration_ms, response_bytes
		FROM access_log`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += fmt.Sprintf(" ORDER BY occurred_at DESC, id DESC LIMIT $%d", len(args))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list access logs: %w", err)
	}
	defer rows.Close()

	var result []AccessLogEntry
	for rows.Next() {
		var e AccessLogEntry
		var rawFilters []byte
		if err := rows.Scan(
			&e.ID, &e.OccurredAt, &e.RequestID, &e.CredentialID, &e.CredentialName, &e.TokenPrefix,
			&e.ClientIP, &e.AccountSlug, &e.OperationID, &e.Method, &e.Path, &e.QueryString, &rawFilters,
			&e.Status, &e.ErrorCode, &e.Attempts, &e.DurationMs, &e.ResponseBytes,
		); err != nil {
			return nil, fmt.Errorf("scan access log: %w", err)
		}
		if err := unmarshalFilters(rawFilters, &e.FixedFilters); err != nil {
			return nil, err
		}
		result = append(result, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate access logs: %w", err)
	}
	return result, nil
}
