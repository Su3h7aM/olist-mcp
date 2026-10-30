package replicasync

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// Checkpoint design: sync_progress carries no page-offset column and the
// schema is immutable for this task, so the engine stores the next page
// offset as JSON in sync_event.message on every page event
// ({"next_offset":N}) and resumes from the latest page event. Offsets only
// move forward after a fully written page, and every writer upserts by
// account and remote id, so replaying a page never duplicates rows.

const (
	// progressPageKind marks one fully fetched list page.
	progressPageKind = "page"
	// progressErrorKind marks a failed fetch that stopped an endpoint.
	progressErrorKind = "error"
)

// progressStateOf returns the stored state for one account endpoint, or ""
// when no row exists yet. It lets per-parent runs skip completed parents.
func progressStateOf(ctx context.Context, database *sql.DB, accountID string, endpointName string) (string, error) {
	var state string
	err := database.QueryRowContext(ctx, `SELECT state FROM sync_progress WHERE account_id = ? AND endpoint = ?`, accountID, endpointName).Scan(&state)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("replicasync: read %s state: %w", endpointName, err)
	}
	return state, nil
}

// progressCheckpointMessage encodes the resume offset for a page event.
func progressCheckpointMessage(nextOffset int64) string {
	encoded, err := json.Marshal(map[string]int64{"next_offset": nextOffset})
	if err != nil {
		return fmt.Sprintf(`{"next_offset":%d}`, nextOffset)
	}
	return string(encoded)
}

// progressParseOffset reads the resume offset back. Anything missing or
// malformed means start from zero; a checkpoint must never block a sync.
func progressParseOffset(message string) int64 {
	var decoded struct {
		NextOffset int64 `json:"next_offset"`
	}
	if err := json.Unmarshal([]byte(message), &decoded); err != nil {
		return 0
	}
	if decoded.NextOffset < 0 {
		return 0
	}
	return decoded.NextOffset
}

// progressMarkRunning opens an endpoint pass, preserving rows_done.
func progressMarkRunning(ctx context.Context, database *sql.DB, accountID string, endpoint Endpoint, nowText string) error {
	const query = `INSERT INTO sync_progress(account_id, endpoint, stage, state, rows_done, updated_at)
		VALUES(?, ?, ?, 'running', 0, ?)
		ON CONFLICT(account_id, endpoint) DO UPDATE SET stage = excluded.stage, state = 'running', last_error = NULL, next_attempt_at = NULL, updated_at = excluded.updated_at`
	if _, err := database.ExecContext(ctx, query, accountID, endpoint.Name, endpoint.Stage, nowText); err != nil {
		return fmt.Errorf("replicasync: mark %s running: %w", endpoint.Name, err)
	}
	return nil
}

// progressCheckpoint records a fully written page without finishing.
func progressCheckpoint(ctx context.Context, database *sql.DB, accountID string, endpoint Endpoint, rowsDone int64, expectedTotal int64, nowText string) error {
	const query = `UPDATE sync_progress
		SET stage = ?, state = 'running', rows_done = ?, last_success_at = ?,
			expected_total = CASE WHEN ? > 0 THEN ? ELSE expected_total END,
			updated_at = ?
		WHERE account_id = ? AND endpoint = ?`
	outcome, err := database.ExecContext(ctx, query, endpoint.Stage, rowsDone, nowText, expectedTotal, expectedTotal, nowText, accountID, endpoint.Name)
	if err != nil {
		return fmt.Errorf("replicasync: checkpoint %s: %w", endpoint.Name, err)
	}
	affected, err := outcome.RowsAffected()
	if err != nil {
		return fmt.Errorf("replicasync: checkpoint %s: %w", endpoint.Name, err)
	}
	if affected > 0 {
		return nil
	}
	const insert = `INSERT INTO sync_progress(account_id, endpoint, stage, state, rows_done, expected_total, last_success_at, updated_at)
		VALUES(?, ?, ?, 'running', ?, NULLIF(?, 0), ?, ?)`
	if _, err := database.ExecContext(ctx, insert, accountID, endpoint.Name, endpoint.Stage, rowsDone, expectedTotal, nowText, nowText); err != nil {
		return fmt.Errorf("replicasync: checkpoint %s: %w", endpoint.Name, err)
	}
	return nil
}

// progressMarkDone closes an endpoint pass as fully fetched.
func progressMarkDone(ctx context.Context, database *sql.DB, accountID string, endpoint Endpoint, rowsDone int64, expectedTotal int64, nowText string) error {
	const query = `UPDATE sync_progress
		SET stage = ?, state = 'done', rows_done = ?, last_success_at = ?,
			expected_total = CASE WHEN ? > 0 THEN ? ELSE expected_total END,
			last_error = NULL, next_attempt_at = NULL, updated_at = ?
		WHERE account_id = ? AND endpoint = ?`
	outcome, err := database.ExecContext(ctx, query, endpoint.Stage, rowsDone, nowText, expectedTotal, expectedTotal, nowText, accountID, endpoint.Name)
	if err != nil {
		return fmt.Errorf("replicasync: mark %s done: %w", endpoint.Name, err)
	}
	affected, err := outcome.RowsAffected()
	if err != nil {
		return fmt.Errorf("replicasync: mark %s done: %w", endpoint.Name, err)
	}
	if affected > 0 {
		return nil
	}
	const insert = `INSERT INTO sync_progress(account_id, endpoint, stage, state, rows_done, expected_total, last_success_at, updated_at)
		VALUES(?, ?, ?, 'done', ?, NULLIF(?, 0), ?, ?)`
	if _, err := database.ExecContext(ctx, insert, accountID, endpoint.Name, endpoint.Stage, rowsDone, expectedTotal, nowText, nowText); err != nil {
		return fmt.Errorf("replicasync: mark %s done: %w", endpoint.Name, err)
	}
	return nil
}

// progressMarkError parks an endpoint after a Source failure. errText holds
// only the API layer error text, which never carries tokens or secrets.
func progressMarkError(ctx context.Context, database *sql.DB, accountID string, endpoint Endpoint, rowsDone int64, errText string, nextAttemptText string, nowText string) error {
	const query = `UPDATE sync_progress
		SET stage = ?, state = 'error', rows_done = ?, last_error = ?, next_attempt_at = ?, updated_at = ?
		WHERE account_id = ? AND endpoint = ?`
	outcome, err := database.ExecContext(ctx, query, endpoint.Stage, rowsDone, errText, nextAttemptText, nowText, accountID, endpoint.Name)
	if err != nil {
		return fmt.Errorf("replicasync: mark %s error: %w", endpoint.Name, err)
	}
	affected, err := outcome.RowsAffected()
	if err != nil {
		return fmt.Errorf("replicasync: mark %s error: %w", endpoint.Name, err)
	}
	if affected > 0 {
		return nil
	}
	const insert = `INSERT INTO sync_progress(account_id, endpoint, stage, state, rows_done, last_error, next_attempt_at, updated_at)
		VALUES(?, ?, ?, 'error', ?, ?, ?, ?)`
	if _, err := database.ExecContext(ctx, insert, accountID, endpoint.Name, endpoint.Stage, rowsDone, errText, nextAttemptText, nowText); err != nil {
		return fmt.Errorf("replicasync: mark %s error: %w", endpoint.Name, err)
	}
	return nil
}

// progressRowsDone reports the cumulative written rows for resume math.
func progressRowsDone(ctx context.Context, database *sql.DB, accountID string, endpointName string) (int64, error) {
	var rowsDone int64
	err := database.QueryRowContext(ctx, `SELECT rows_done FROM sync_progress WHERE account_id = ? AND endpoint = ?`, accountID, endpointName).Scan(&rowsDone)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("replicasync: read %s rows: %w", endpointName, err)
	}
	return rowsDone, nil
}

// progressResumeOffset returns the next offset after the last page event.
func progressResumeOffset(ctx context.Context, database *sql.DB, accountID string, endpointName string) (int64, error) {
	var message sql.NullString
	err := database.QueryRowContext(ctx, `SELECT message FROM sync_event WHERE account_id = ? AND endpoint = ? AND kind IN (?, 'pass_start') ORDER BY id DESC LIMIT 1`, accountID, endpointName, progressPageKind).Scan(&message)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("replicasync: read %s checkpoint: %w", endpointName, err)
	}
	if !message.Valid {
		return 0, nil
	}
	return progressParseOffset(message.String), nil
}

// progressWriteEvent appends one sync_event row with counts only.
func progressWriteEvent(ctx context.Context, database *sql.DB, accountID string, endpointName string, kind string, fetched int64, written int64, stubbed int64, rejected int64, requests int64, durationMs int64, message string, nowText string) error {
	const query = `INSERT INTO sync_event(account_id, endpoint, kind, fetched, written, stubbed, rejected, requests, rate_remaining, duration_ms, message, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, NULL, ?, ?, ?)`
	if _, err := database.ExecContext(ctx, query, accountID, endpointName, kind, fetched, written, stubbed, rejected, requests, durationMs, message, nowText); err != nil {
		return fmt.Errorf("replicasync: record %s event: %w", endpointName, err)
	}
	return nil
}

// progressPass reads durable completion and pass state before opening a pass.
func progressPass(ctx context.Context, db *sql.DB, account, endpoint string) (bool, string, string, string, bool, error) {
	var completed, rejected bool
	var watermark, started sql.NullString
	var state string
	err := db.QueryRowContext(ctx, `SELECT full_completed, watermark, pass_started_at, state, pass_rejected FROM sync_progress WHERE account_id=? AND endpoint=?`, account, endpoint).Scan(&completed, &watermark, &started, &state, &rejected)
	if err == sql.ErrNoRows {
		return false, "", "", "", false, nil
	}
	return completed, watermark.String, started.String, state, rejected, err
}

func progressStartPass(ctx context.Context, db *sql.DB, account string, endpoint Endpoint, started string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE sync_progress SET pass_started_at=?, pass_rejected=0 WHERE account_id=? AND endpoint=?`, started, account, endpoint.Name); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sync_event(account_id, endpoint, kind, message, created_at) VALUES(?, ?, 'pass_start', ?, ?)`, account, endpoint.Name, progressCheckpointMessage(0), started); err != nil {
		return err
	}
	return tx.Commit()
}

func progressFinishPass(ctx context.Context, db *sql.DB, account string, endpoint Endpoint, watermark string) error {
	_, err := db.ExecContext(ctx, `UPDATE sync_progress SET full_completed=1, watermark=CASE WHEN pass_rejected=0 THEN NULLIF(?, '') ELSE watermark END, pass_started_at=NULL WHERE account_id=? AND endpoint=?`, watermark, account, endpoint.Name)
	return err
}

func progressReject(ctx context.Context, db *sql.DB, account, endpoint string) error {
	_, err := db.ExecContext(ctx, `UPDATE sync_progress SET pass_rejected=1 WHERE account_id=? AND endpoint=?`, account, endpoint)
	return err
}
