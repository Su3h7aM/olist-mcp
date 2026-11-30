package telemetry

import (
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5/pgconn"
)

// A phrase can be supplied by another package only as a string constant.
type phrase string

type declaredCause struct {
	phrase phrase
	cause  error
}

func (e *declaredCause) Error() string { return string(e.phrase) }
func (e *declaredCause) Unwrap() error { return e.cause }

// NewCause declares a fixed error description that is safe to persist.
func NewCause(text phrase) error { return WrapCause(text, nil) }

// WrapCause declares a fixed description and preserves the original cause.
func WrapCause(text phrase, cause error) error {
	return &declaredCause{phrase: text, cause: cause}
}

// CauseText returns the first fixed description, if present.
func CauseText(err error) string {
	for cause := err; cause != nil; cause = next(cause) {
		if declared, ok := cause.(*declaredCause); ok {
			return declared.Error()
		}
	}
	if cause, ok := errors.AsType[*declaredCause](err); ok {
		return cause.Error()
	}
	return ""
}

// FailureFields returns diagnostic metadata without the request or error text.
func FailureFields(err error) []slog.Attr {
	attrs := []slog.Attr{slog.String("stage", StageOf(err)), slog.String("error", Describe(err))}
	var operation string
	var status int
	var offset *int64
	var id int64
	for cause := err; cause != nil; cause = next(cause) {
		f, ok := cause.(*Failure)
		if !ok {
			continue
		}
		if f.Operation != "" {
			operation = f.Operation
			status = f.Status
		}
		if f.Status != 0 {
			status = f.Status
		}
		if f.Offset != nil {
			offset = f.Offset
		}
		if f.RecordID != 0 {
			id = f.RecordID
		}
	}
	if operation != "" {
		attrs = append(attrs, slog.String("operation_id", operation))
	}
	if status != 0 {
		attrs = append(attrs, slog.Int("http_status", status))
	}
	if offset != nil {
		attrs = append(attrs, slog.Int64("offset", *offset))
	}
	if id != 0 {
		attrs = append(attrs, slog.Int64("record_id", id))
	}
	if db, ok := errors.AsType[*pgconn.PgError](err); ok {
		attrs = append(attrs, slog.String("sqlstate", db.Code))
		if db.ConstraintName != "" {
			attrs = append(attrs, slog.String("constraint", db.ConstraintName))
		}
		if db.ColumnName != "" {
			attrs = append(attrs, slog.String("column", db.ColumnName))
		}
	}
	return attrs
}
