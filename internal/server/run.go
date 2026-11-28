package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

// Time limits of a connection that do not depend on the handler.
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 15 * time.Second
	idleTimeout       = 60 * time.Second
)

// Listener is one HTTP server and the open socket that it serves.
type Listener struct {
	name   string
	server *http.Server
	socket net.Listener
}

// Listen opens the socket of one server. writeTimeout limits the time to
// answer a request, so it must be above the time that the handler can take. It
// is also the time that a shutdown waits for the requests in flight.
func Listen(logger *slog.Logger, name, address string, handler http.Handler, writeTimeout time.Duration) (*Listener, error) {
	if writeTimeout <= 0 {
		return nil, errors.New("server: the write timeout must be positive")
	}
	socket, err := net.Listen("tcp", address)
	if err != nil {
		return nil, fmt.Errorf("listen for %s: %w", name, err)
	}
	return &Listener{name: name, socket: socket, server: &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(logger.With("listener", name).Handler(), slog.LevelWarn),
	}}, nil
}

// Addr returns the address of the socket.
func (l *Listener) Addr() net.Addr { return l.socket.Addr() }

// OnStop calls f when the server starts to stop, so that a handler that runs
// until its caller leaves can end before the shutdown waits for it. Call it
// before Serve.
func (l *Listener) OnStop(f func()) { l.server.RegisterOnShutdown(f) }

// Close closes the socket of a listener that was never served.
func (l *Listener) Close() error { return l.socket.Close() }

// Serve serves all listeners until ctx ends or one of them fails. Then it
// stops all of them: no new connection is accepted, and the requests in flight
// get the write timeout of their server to end. It returns when all servers
// stopped. The result is nil after a clean stop that ctx caused.
func Serve(ctx context.Context, logger *slog.Logger, listeners ...*Listener) error {
	served := make(chan error, len(listeners))
	for _, l := range listeners {
		logger.Info("listening", "listener", l.name, "address", l.Addr().String())
		go func() {
			err := l.server.Serve(l.socket)
			if errors.Is(err, http.ErrServerClosed) {
				err = nil
			} else {
				err = fmt.Errorf("serve %s: %w", l.name, err)
			}
			served <- err
		}()
	}

	var failures []error
	running := len(listeners)
	select {
	case <-ctx.Done():
	case err := <-served:
		failures = append(failures, err)
		running--
	}

	logger.Info("stopping")
	var wg sync.WaitGroup
	stopped := make([]error, len(listeners))
	for i, l := range listeners {
		wg.Go(func() { stopped[i] = l.stop() })
	}
	wg.Wait()
	for range running {
		failures = append(failures, <-served)
	}
	return errors.Join(append(failures, stopped...)...)
}

// stop shuts the server down. It cuts the connections that do not end in time,
// which also ends the contexts of their requests.
func (l *Listener) stop() error {
	ctx, cancel := context.WithTimeout(context.Background(), l.server.WriteTimeout)
	defer cancel()
	if err := l.server.Shutdown(ctx); err != nil {
		return errors.Join(fmt.Errorf("stop %s: %w", l.name, err), l.server.Close())
	}
	return nil
}
