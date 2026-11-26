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

// Describe says why something failed, for a log line.
//
// It never uses the text of the error. The text of an error from a library can
// hold parts of a request or of a response, such as a token, a query string or
// personal data. The description has fixed words for the known causes, the
// operation and the system error of a network failure, the SQLSTATE of a
// database failure, and the type of the innermost error.
func Describe(err error) string {
	if err == nil {
		return ""
	}
	var details []string
	add := func(format string, args ...any) { details = append(details, fmt.Sprintf(format, args...)) }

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

// innermost follows the chain of an error to its last cause. For an error that
// wraps several errors, the last one is the cause.
func innermost(err error) error {
	for {
		switch wrapper := err.(type) {
		case interface{ Unwrap() error }:
			if next := wrapper.Unwrap(); next != nil {
				err = next
				continue
			}
		case interface{ Unwrap() []error }:
			if next := wrapper.Unwrap(); len(next) > 0 {
				err = next[len(next)-1]
				continue
			}
		}
		return err
	}
}
