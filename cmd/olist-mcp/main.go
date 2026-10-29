// Command olist-mcp serves the Olist ERP mirror over the Model Context Protocol
// and owns the OAuth authorization server that fronted agents sign in to.
//
// It is the only entry point: there is no command-line client. Every MCP request
// is authorized against an account-scoped grant, and the owner reaches the
// mirror only through the admin pages behind the configured password.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/su3h7am/olist-mcp/internal/config"
)

func main() {
	configPath := flag.String("config", "", "path to the JSON configuration file")
	generate := flag.Bool("generate-owner-secret", false, "print a new owner password and its configuration hash, then exit")
	keygen := flag.Bool("generate-token-key", false, "print a new token encryption key, then exit")
	flag.Parse()

	if *generate {
		if err := printOwnerSecret(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *keygen {
		if err := printTokenKey(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *configPath == "" {
		log.Fatal("-config is required; generate credentials with -generate-owner-secret and -generate-token-key")
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// run blocks until the context ends; without a signal the daemon would serve
	// forever, which is the intended behaviour of an always-on server.
	if err := run(ctx, cfg); err != nil {
		log.Fatal(err)
	}
}

// printOwnerSecret writes the password to stdout once and the hash to stderr, so
// the two can be redirected separately. Only the hash belongs in the config file.
func printOwnerSecret() error {
	password, hash, err := config.GenerateOwnerSecret()
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(os.Stdout, password); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "owner_password_hash: %s\n", hash)
	return nil
}

// printTokenKey writes a fresh 32-byte key, base64 encoded, to stdout.
func printTokenKey() error {
	_, key, err := newTokenKey()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, key)
	return err
}

// run starts the HTTP server and blocks until ctx is cancelled.
func run(ctx context.Context, cfg *config.Config) error {
	if cfg == nil {
		return errors.New("configuration required")
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	app, err := newApp(ctx, cfg)
	if err != nil {
		return err
	}
	defer app.Close()

	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS13},
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	log.Printf("olist-mcp listening at http://%s (public origin %s)", listener.Addr(), cfg.PublicURL)

	// Background sync runs in its own context so a slow account cannot delay
	// shutdown; Close waits for the workers it started.
	app.StartSync(ctx)

	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		shutdownErr := server.Shutdown(shutdown)
		serveErr := <-done
		if shutdownErr != nil {
			return shutdownErr
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return serveErr
		}
		return nil
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// dataPath joins a file name to the configured data directory.
func dataPath(cfg *config.Config, name string) string {
	return filepath.Join(cfg.DataDir, name)
}
