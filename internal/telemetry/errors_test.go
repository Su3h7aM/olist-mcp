package telemetry

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"syscall"
	"testing"
)

type fakeDatabaseError struct{}

func (fakeDatabaseError) Error() string    { return "ERROR: value fake-secret-value is not valid" }
func (fakeDatabaseError) SQLState() string { return "23505" }

func TestDescribe(t *testing.T) {
	const secret = "fake-secret-value"
	sentinel := errors.New("transport failure " + secret)
	for name, test := range map[string]struct {
		err  error
		want []string
	}{
		"plain text":   {errors.New(secret), []string{"type *errors.errorString"}},
		"wrapped":      {fmt.Errorf("%s: %w", secret, context.Canceled), []string{"canceled"}},
		"deadline":     {context.DeadlineExceeded, []string{"deadline exceeded"}},
		"database":     {fmt.Errorf("read: %w", fakeDatabaseError{}), []string{"SQLSTATE 23505", "type telemetry.fakeDatabaseError"}},
		"URL":          {&url.Error{Op: "Get", URL: "https://olist.test/?q=" + secret, Err: errors.New(secret)}, []string{"type *errors.errorString"}},
		"name lookup":  {&net.DNSError{Err: secret, Name: secret, IsNotFound: true}, []string{"name lookup failed (not found: true, timeout: false)"}},
		"system error": {fmt.Errorf("%w: %w", sentinel, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}), []string{"network operation dial", syscall.ECONNREFUSED.Error(), "type syscall.Errno"}},
		"declared failure": {&Failure{Stage: "list", Detail: "deposits list: expected array or page, got object with keys [itens paginacao]", Cause: errors.New(secret)},
			[]string{"stage list", "expected array or page", "got object with keys [itens paginacao]", "type *errors.errorString"}},
	} {
		got := Describe(test.err)
		if strings.Contains(got, secret) {
			t.Errorf("%s: the description holds data of the error: %q", name, got)
		}
		for _, want := range test.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q does not contain %q", name, got, want)
			}
		}
	}
	if got := Describe(nil); got != "" {
		t.Errorf("Describe(nil) = %q", got)
	}
}
