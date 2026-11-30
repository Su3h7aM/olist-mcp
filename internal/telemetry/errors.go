package telemetry

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"
)

// A Failure says where a failure happened and what went wrong, in words that
// the code builds. Describe prints these words and no other text.
//
// The words must stay safe for a log line: Stage is a fixed word for the step
// that failed, and Detail may name the keys of a response but never a value of
// it, a token or personal data. Never build Detail with the text of Cause.
type Failure struct {
	Stage     string
	Detail    string
	Operation string
	Status    int
	Offset    *int64
	RecordID  int64
	Cause     error
}

// Error returns the declared words, or the description of the cause.
func (f *Failure) Error() string {
	words := make([]string, 0, 2)
	for _, word := range []string{f.Stage, f.Detail} {
		if word != "" {
			words = append(words, word)
		}
	}
	if len(words) == 0 {
		return Describe(f.Cause)
	}
	return strings.Join(words, ": ")
}

// Unwrap returns the cause, so that the tests of a failure still find it.
func (f *Failure) Unwrap() error { return f.Cause }

// StageOf returns the stage that the first Failure in the chain declares, or an
// empty string when the chain declares none. The words of a stage are fixed.
func StageOf(err error) string {
	for err != nil {
		if failure, ok := err.(*Failure); ok && failure.Stage != "" {
			return failure.Stage
		}
		err = next(err)
	}
	return ""
}

// Describe says why something failed, for a log line.
//
// It never uses the text of the error. The text of an error from a library can
// hold parts of a request or of a response, such as a token, a query string or
// personal data. The description has the stage and the detail that the failures
// of the chain declare, fixed words for the known causes, the operation and the
// system error of a network failure, the SQLSTATE of a database failure, and
// the type of the innermost error.
func Describe(err error) string {
	if err == nil {
		return ""
	}
	var details []string
	add := func(format string, args ...any) { details = append(details, fmt.Sprintf(format, args...)) }

	for cause := err; cause != nil; cause = next(cause) {
		failure, ok := cause.(*Failure)
		if !ok {
			continue
		}
		if failure.Stage != "" {
			add("stage %s", failure.Stage)
		}
		if failure.Detail != "" {
			add("%s", failure.Detail)
		}
	}
	if text := CauseText(err); text != "" {
		add("%s", text)
	}
	if errors.Is(err, context.Canceled) {
		add("canceled")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		add("deadline exceeded")
	}
	if dns, ok := errors.AsType[*net.DNSError](err); ok {
		add("name lookup failed (not found: %t, timeout: %t)", dns.IsNotFound, dns.IsTimeout)
	}
	if op, ok := errors.AsType[*net.OpError](err); ok {
		add("network operation %s", op.Op)
	}
	if errno, ok := errors.AsType[syscall.Errno](err); ok {
		add("%s", errno.Error()) // a fixed text of the operating system
	}
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		add("certificate verification failed")
	}
	if state, ok := errors.AsType[sqlState](err); ok {
		add("SQLSTATE %s", state.SQLState())
	}
	add("type %T", innermost(err))
	return strings.Join(details, "; ")
}

// sqlState is the part of a PostgreSQL error that holds no data.
type sqlState interface {
	error
	SQLState() string
}

// innermost follows the chain of an error to its last cause.
func innermost(err error) error {
	for cause := next(err); cause != nil; cause = next(err) {
		err = cause
	}
	return err
}

// next returns the cause of an error. For an error that wraps several errors,
// the last one is the cause.
func next(err error) error {
	switch wrapper := err.(type) {
	case interface{ Unwrap() error }:
		return wrapper.Unwrap()
	case interface{ Unwrap() []error }:
		if causes := wrapper.Unwrap(); len(causes) > 0 {
			return causes[len(causes)-1]
		}
	}
	return nil
}
