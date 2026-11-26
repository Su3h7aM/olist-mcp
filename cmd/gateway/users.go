package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/term"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/config"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

var userCommands = map[string]commandFunc{
	"create":         changeUser("create", (*admin.Users).Create),
	"reset-password": changeUser("reset-password", (*admin.Users).Reset),
}

func userCommand(env commandEnv, args []string) error {
	return dispatch(env, args, userCommands, "usage: gateway user <create|reset-password> <username>")
}

func changeUser(action string, change func(*admin.Users, context.Context, string, []byte) error) commandFunc {
	return func(env commandEnv, args []string) error {
		if len(args) != 1 || args[0] == "--help" || args[0] == "-h" {
			return fmt.Errorf("usage: gateway user %s <username> (read password from stdin)", action)
		}
		if len(args[0]) == 0 || args[0][0] == '-' {
			return errors.New("a username is required")
		}
		password, err := readPassword(env.stdin, env.stderr)
		defer clear(password)
		if err != nil {
			return err
		}
		return withStore(env, false, func(_ config.Config, _ *pgxpool.Pool, store *storage.Store) error {
			if err := change(admin.NewUsers(store), env.ctx, args[0], password); err != nil {
				return fmt.Errorf("user %s failed: %s", action, admin.UserError(err))
			}
			_, err = fmt.Fprintln(env.stdout, "User updated.")
			return err
		})
	}
}

func readPassword(stdin io.Reader, stderr io.Writer) ([]byte, error) {
	if file, ok := stdin.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		return readTerminalPassword(int(file.Fd()), stderr)
	}
	input, err := io.ReadAll(io.LimitReader(stdin, admin.MaxPasswordBytes+3))
	if err != nil {
		clear(input)
		return nil, errors.New("cannot read password from stdin")
	}
	password := bytes.TrimSuffix(bytes.TrimSuffix(input, []byte("\n")), []byte("\r"))
	if len(password) > admin.MaxPasswordBytes {
		clear(input)
		return nil, errors.New("password is too long")
	}
	return password, nil
}

func readTerminalPassword(fd int, stderr io.Writer) ([]byte, error) {
	fmt.Fprint(stderr, "Password: ")
	first, err := term.ReadPassword(fd)
	fmt.Fprintln(stderr)
	if err != nil {
		clear(first)
		return nil, errors.New("cannot read password from terminal")
	}
	fmt.Fprint(stderr, "Confirm password: ")
	second, err := term.ReadPassword(fd)
	fmt.Fprintln(stderr)
	defer clear(second)
	if err != nil {
		clear(first)
		return nil, errors.New("cannot read password from terminal")
	}
	if subtle.ConstantTimeCompare(first, second) != 1 {
		clear(first)
		return nil, errors.New("passwords do not match")
	}
	if len(first) > admin.MaxPasswordBytes {
		clear(first)
		return nil, errors.New("password is too long")
	}
	return first, nil
}
