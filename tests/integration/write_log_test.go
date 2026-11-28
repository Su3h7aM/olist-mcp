//go:build integration

package integration

import (
	"context"
	"crypto/sha256"
	"net/http"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
)

func TestWriteLogClaimAndReplay(t *testing.T) {
	e := newEnv(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	credential, err := e.creds.Create(ctx, admin.Actor{}, "write log fixture")
	if err != nil {
		t.Fatal(err)
	}
	log := writes.NewLog(e.pool)
	intent := writes.Intent{
		Key:         writes.Key{CredentialID: credential.Credential.ID, AccountID: e.ids[companies[0]], RequestID: sha256.Sum256([]byte("fixture-key"))},
		Fingerprint: sha256.Sum256([]byte("fixture-request")), OperationID: "AtualizarPedidoAction", Path: "/pedidos/5",
	}
	type claim struct {
		won bool
		err error
	}
	claims := make(chan claim, 8)
	for range cap(claims) {
		go func() {
			won, err := log.Claim(ctx, intent)
			claims <- claim{won, err}
		}()
	}
	winners := 0
	for range cap(claims) {
		c := await(t, claims)
		if c.err != nil {
			t.Fatal(c.err)
		}
		if c.won {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("claim winners = %d, want one", winners)
	}
	entry, err := log.Find(ctx, intent.Key)
	if err != nil || entry == nil || entry.Response != nil || entry.Fingerprint != intent.Fingerprint {
		t.Fatalf("unfinished entry = %+v, %v", entry, err)
	}
	if err := log.Finish(ctx, intent.Key, http.StatusNoContent, &olist.Response{Status: http.StatusNoContent}); err != nil {
		t.Fatal(err)
	}
	entry, err = log.Find(ctx, intent.Key)
	if err != nil || entry == nil || entry.Response == nil || entry.Response.Status != http.StatusNoContent || len(entry.Response.Body) != 0 {
		t.Fatalf("finished entry = %+v, %v", entry, err)
	}
	if err := log.Finish(ctx, intent.Key, 0, nil); err == nil {
		t.Fatal("second finish succeeded")
	}
	intent.AccountID = e.ids[companies[1]]
	if won, err := log.Claim(ctx, intent); err != nil || !won {
		t.Fatalf("claim for another account = %v, %v", won, err)
	}
}
