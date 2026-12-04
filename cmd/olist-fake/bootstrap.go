package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/keyring"
	"github.com/Su3h7aM/olist-mcp/internal/olistfake"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const sandboxDSN = "postgres://postgres@127.0.0.1:5432/olist_sandbox?sslmode=disable"

func stateFile(path, name string) string { return filepath.Join(path, name) }

func bootstrap(ctx context.Context, contract *olistfake.Contract, path, account string) error {
	pool, err := sandboxPool(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	// The copy is disposable and every copied credential is revoked below, so
	// its grant cutover needs no review.
	cutover, err := storage.PreflightGrantCutover(ctx, pool)
	if err != nil {
		return stageError("read the grants of the database copy", err)
	}
	if err := storage.Migrate(ctx, pool, storage.ApproveGrantCutover(cutover.Digest)); err != nil {
		return stageError("migrate the database copy", err)
	}
	var id, slug string
	err = pool.QueryRow(ctx, `SELECT id::text, slug FROM accounts
 WHERE status <> 'disabled' AND ($1 = '' OR slug = $1)
 ORDER BY (status = 'active') DESC, slug LIMIT 1`, account).Scan(&id, &slug)
	if err != nil {
		return stageError("select the sandbox account", err)
	}
	access, refresh := rand.Text(), rand.Text()
	keys := make([]byte, 32)
	rand.Read(keys)
	key := "sandbox:" + base64.StdEncoding.EncodeToString(keys)
	keyring, err := keyring.Parse(key)
	if err != nil {
		return stageError("create the sandbox keyring", err)
	}
	store := storage.New(pool, keyring)
	if err := clearPilotAuth(ctx, pool, id); err != nil {
		return stageError("clear copied authorization", err)
	}
	if _, err := store.UpdateBudgetSchedule(ctx, slug, nil, storage.AuditEvent{Action: "account.budget"}); err != nil {
		return stageError("use the sandbox request budget", err)
	}
	if err := store.UpdateClientCredentials(ctx, slug, "sandbox", []byte(rand.Text()), storage.AuditEvent{Action: "account.credentials"}); err != nil {
		return stageError("replace the OAuth client", err)
	}
	now := time.Now()
	expiry := now.Add(24 * time.Hour)
	if err := store.SaveTokens(ctx, id, []byte("00000000000000"), storage.Tokens{
		Access: access, Refresh: refresh, AccessExpiry: now.Add(4 * time.Hour), RefreshExpiry: &expiry, ObtainedAt: now,
	}); err != nil {
		return stageError("seal sandbox OAuth tokens", err)
	}
	token, err := createCredential(ctx, store, slug)
	if err != nil {
		return err
	}
	seed, err := contract.SeedReplica(ctx, pool, id, access, refresh)
	if err != nil {
		return err
	}
	if err := writeSeed(path, seed); err != nil {
		return stageError("write the sandbox seed", err)
	}
	for name, data := range map[string]string{"keyring": key, "token": token, "account": slug} {
		if err := os.WriteFile(stateFile(path, name), []byte(data+"\n"), 0600); err != nil {
			return stageError("write private sandbox state", err)
		}
	}
	return nil
}

func sandboxPool(ctx context.Context) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, sandboxDSN)
	if err != nil {
		return nil, stageError("open the sandbox database", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, stageError("connect to the sandbox database", err)
	}
	return pool, nil
}

func clearPilotAuth(ctx context.Context, pool *pgxpool.Pool, account string) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for _, query := range []string{
			"DELETE FROM oauth_authorization_states",
			"DELETE FROM dashboard_sessions",
			"DELETE FROM oauth_tokens",
			"UPDATE credentials SET status = 'revoked', revoked_at = COALESCE(revoked_at, now())",
			"UPDATE accounts SET identity_key_id = NULL, identity_nonce = NULL, identity_ciphertext = NULL",
		} {
			if _, err := tx.Exec(ctx, query); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM client_credentials WHERE account_id <> $1", account); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE accounts SET status = 'disabled' WHERE id <> $1", account)
		return err
	})
}

func createCredential(ctx context.Context, store *storage.Store, slug string) (string, error) {
	service := admin.NewCredentials(store)
	actor := admin.Actor{}
	created, err := service.Create(ctx, actor, "Sandbox check")
	if err != nil {
		return "", stageError("create the sandbox credential", err)
	}
	levels := make(map[string]catalog.Capability)
	for _, op := range catalog.Operations() {
		scope := op.Scope()
		if scope.Offered() && (op.MirrorRead() || op.MirrorWrite()) && !levels[scope.Module].Includes(scope.Capability) {
			levels[scope.Module] = scope.Capability
		}
	}
	var grants []storage.ModuleGrant
	for _, module := range slices.Sorted(maps.Keys(levels)) {
		grants = append(grants, storage.ModuleGrant{Module: module, Level: levels[module]})
	}
	if err := service.SetPermissions(ctx, actor, created.Credential.ID, []string{slug}, grants); err != nil {
		return "", stageError("grant sandbox permissions", err)
	}
	return created.Token, nil
}

func writeSeed(path string, seed olistfake.Seed) error {
	file, err := os.OpenFile(stateFile(path, "seed.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(file).Encode(seed), file.Close())
}

func stageError(stage string, err error) error {
	var sql interface{ SQLState() string }
	if errors.As(err, &sql) {
		return fmt.Errorf("cannot %s (SQLSTATE %s)", stage, sql.SQLState())
	}
	return fmt.Errorf("cannot %s", stage)
}
