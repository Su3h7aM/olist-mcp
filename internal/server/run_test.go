package server

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"
)

var quiet = slog.New(slog.DiscardHandler)

// listen opens a listener on a free port of the loopback interface.
func listen(t *testing.T, handler http.HandlerFunc, writeTimeout time.Duration) *Listener {
	t.Helper()
	l, err := Listen(quiet, "test", "127.0.0.1:0", handler, writeTimeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

type answer struct {
	body string
	err  error
}

func fetch(l *Listener) <-chan answer {
	result := make(chan answer, 1)
	go func() {
		client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
		res, err := client.Get("http://" + l.Addr().String())
		if err != nil {
			result <- answer{err: err}
			return
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		result <- answer{string(body), err}
	}()
	return result
}

func await[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("timed out")
		panic("unreachable")
	}
}

func refused(t *testing.T, l *Listener) bool {
	t.Helper()
	conn, err := net.DialTimeout("tcp", l.Addr().String(), time.Second)
	if err != nil {
		return true
	}
	conn.Close()
	return false
}

func TestServeWaitsForRequestsInFlight(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	slow := listen(t, func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		io.WriteString(w, "done")
	}, time.Minute)
	other := listen(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "other") }, time.Minute)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, quiet, slow, other) }()

	if got := await(t, fetch(other)); got != (answer{body: "other"}) {
		t.Fatalf("other listener = %+v", got)
	}
	inFlight := fetch(slow)
	await(t, started)
	cancel()
	// Both sockets close while a request is still in flight.
	deadline := time.Now().Add(10 * time.Second)
	for !refused(t, slow) || !refused(t, other) {
		if time.Now().After(deadline) {
			t.Fatal("a listener still accepts connections")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-served:
		t.Fatalf("Serve returned with a request in flight: %v", err)
	default:
	}
	close(release)
	if got := await(t, inFlight); got != (answer{body: "done"}) {
		t.Errorf("request in flight = %+v", got)
	}
	if err := await(t, served); err != nil {
		t.Errorf("Serve = %v", err)
	}
}

func TestServeCutsRequestsAfterTheWriteTimeout(t *testing.T) {
	started, ended := make(chan struct{}), make(chan struct{})
	hung := listen(t, func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(ended)
	}, 100*time.Millisecond)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, quiet, hung) }()
	inFlight := fetch(hung)
	await(t, started)
	cancel()
	if err := await(t, served); err == nil {
		t.Error("Serve reports no cut request")
	}
	await(t, ended)
	if got := await(t, inFlight); got.err == nil {
		t.Errorf("cut request = %+v", got)
	}
}

func TestServeStopsAllWhenOneFails(t *testing.T) {
	handler := func(http.ResponseWriter, *http.Request) {}
	broken, other := listen(t, handler, time.Second), listen(t, handler, time.Second)
	if err := broken.Close(); err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- Serve(t.Context(), quiet, broken, other) }()
	if err := await(t, served); err == nil {
		t.Error("Serve = nil, want the failure")
	}
	if !refused(t, other) {
		t.Error("the other listener still accepts connections")
	}
}

func TestListenRejects(t *testing.T) {
	handler := http.NotFoundHandler()
	if _, err := Listen(quiet, "test", "127.0.0.1:0", handler, 0); err == nil {
		t.Error("Listen accepted no write timeout")
	}
	used := listen(t, handler.ServeHTTP, time.Second)
	if _, err := Listen(quiet, "test", used.Addr().String(), handler, time.Second); err == nil {
		t.Error("Listen accepted a used address")
	}
}
