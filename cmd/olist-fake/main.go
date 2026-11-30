package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/olistfake"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "olist-fake:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("expected serve, bootstrap, or check")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	spec := flags.String("spec", "", "local pinned OpenAPI file")
	state := flags.String("state", "", "private sandbox state directory")
	listen := flags.String("listen", "127.0.0.1:8788", "fake listen address")
	account := flags.String("account", "", "account slug to copy into the fake")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || *state == "" {
		return errors.New("invalid sandbox arguments")
	}
	contract, err := olistfake.LoadContract(*spec)
	if err != nil {
		return err
	}
	switch args[0] {
	case "serve":
		seed, err := olistfake.ReadSeed(stateFile(*state, "seed.json"))
		if err != nil {
			return err
		}
		handler, err := olistfake.NewServer(contract, seed)
		if err != nil {
			return err
		}
		server := &http.Server{Addr: *listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}
		if server.ListenAndServe() != nil {
			return errors.New("fake Olist server stopped")
		}
		return nil
	case "check":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		return check(ctx, contract, *state)
	case "bootstrap":
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		return bootstrap(ctx, contract, *state, *account)
	default:
		return errors.New("unknown sandbox command")
	}
}
