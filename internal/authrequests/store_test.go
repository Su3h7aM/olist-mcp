package authrequests

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// Secrets are compared with bytes.Contains and never printed.
const (
	testClient   = "client-one"
	testRedirect = "https://client.example/callback"
	testResource = "https://olist.example.com/mcp"
	testScope    = "olist:read"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func verifier(t *testing.T) (string, string) {
	t.Helper()
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	v := base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(v))
	return v, base64.RawURLEncoding.EncodeToString(sum[:])
}

func openDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func newTestStore(t *testing.T) (*Store, *clock, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "control.db")
	clk := &clock{t: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)}
	s, err := newStore(context.Background(), openDB(t, path), clk.now)
	if err != nil {
		t.Fatal(err)
	}
	return s, clk, path
}

func goodRequest(t *testing.T) (Request, string) {
	t.Helper()
	v, challenge := verifier(t)
	return Request{ClientID: testClient, RedirectURI: testRedirect, CodeChallenge: challenge, Scope: testScope, Resource: testResource}, v
}

func TestFullFlowIssuesOneGrantWithBoundAccounts(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t)
	req, v := goodRequest(t)
	id, err := s.Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	code, err := s.Approve(ctx, id, "owner", []string{"acc-a", "acc-b"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.Consume(ctx, code, testClient, testRedirect, v)
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if g.Owner != "owner" || g.Scope != testScope || g.Resource != testResource || g.ClientID != testClient {
		t.Fatalf("grant = %+v", g)
	}
	if len(g.Accounts) != 2 || g.Accounts[0] != "acc-a" || g.Accounts[1] != "acc-b" {
		t.Fatalf("accounts = %v", g.Accounts)
	}
}

func TestRawSecretsNeverStored(t *testing.T) {
	ctx := context.Background()
	s, _, path := newTestStore(t)
	req, v := goodRequest(t)
	id, err := s.Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	code, err := s.Approve(ctx, id, "owner", []string{"acc-a"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path, path + "-wal"} {
		raw, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		for _, secret := range []string{id, code, v} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatalf("raw secret found in %s", filepath.Base(name))
			}
		}
	}
	// The stored hash of the code must equal SHA-256 of the code, so the row is usable.
	var stored []byte
	if err := s.db.QueryRowContext(ctx, `SELECT code_hash FROM oauth_auth_codes`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256([]byte(code))
	if !bytes.Equal(stored, want[:]) {
		t.Fatal("code hash does not match SHA-256 of the issued code")
	}
	if _, err := s.Consume(ctx, code, testClient, testRedirect, v); err != nil {
		t.Fatalf("hashed lookup failed: %v", err)
	}
}

func TestUnapprovedRequestCannotYieldCode(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t)
	req, v := goodRequest(t)
	if _, err := s.Create(ctx, req); err != nil {
		t.Fatal(err)
	}
	// A guessed code has no row, so it is refused.
	guess, _ := randomSecret()
	if _, err := s.Consume(ctx, guess, testClient, testRedirect, v); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("guessed code: %v", err)
	}
	var codes int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM oauth_auth_codes`).Scan(&codes); err != nil {
		t.Fatal(err)
	}
	if codes != 0 {
		t.Fatalf("%d codes exist before approval", codes)
	}
}

func TestDeniedRequestCannotBeApproved(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t)
	req, _ := goodRequest(t)
	id, err := s.Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Deny(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, id, "owner", []string{"acc-a"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("approving a denied request: %v", err)
	}
	if err := s.Deny(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("denying twice: %v", err)
	}
}

func TestApprovalInputsValidated(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t)
	req, v := goodRequest(t)
	id, err := s.Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	bad := map[string]struct {
		id, owner string
		accounts  []string
	}{
		"no accounts":       {id, "owner", nil},
		"empty account":     {id, "owner", []string{""}},
		"duplicate account": {id, "owner", []string{"acc-a", "acc-a"}},
		"bad account chars": {id, "owner", []string{"acc a"}},
		"empty owner":       {id, " ", []string{"acc-a"}},
		"empty request id":  {"", "owner", []string{"acc-a"}},
		"too many accounts": {id, "owner", manyAccounts(51)},
	}
	for name, tc := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := s.Approve(ctx, tc.id, tc.owner, tc.accounts); err == nil {
				t.Fatal("invalid approval accepted")
			}
		})
	}
	// Rejected approvals leave no approval behind, so a valid one still succeeds.
	code, err := s.Approve(ctx, id, "owner", []string{"acc-a"})
	if err != nil {
		t.Fatalf("valid approval after rejections: %v", err)
	}
	if _, err := s.Consume(ctx, code, testClient, testRedirect, v); err != nil {
		t.Fatal(err)
	}
}

func manyAccounts(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "acc-" + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + string(rune('0'+i%10))
	}
	return out
}

func TestSecondApprovalRefused(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t)
	req, _ := goodRequest(t)
	id, err := s.Create(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, id, "owner", []string{"acc-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, id, "owner", []string{"acc-a", "acc-b"}); !errors.Is(err, ErrAlreadyApproved) {
		t.Fatalf("second approval: %v", err)
	}
}

func TestReplayIsRejected(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t)
	req, v := goodRequest(t)
	id, _ := s.Create(ctx, req)
	code, err := s.Approve(ctx, id, "owner", []string{"acc-a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Consume(ctx, code, testClient, testRedirect, v); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Consume(ctx, code, testClient, testRedirect, v); !errors.Is(err, ErrCodeUsed) {
		t.Fatalf("replay: %v", err)
	}
}

// Exactly one of many concurrent consumers may win.
func TestConcurrentConsumeHasOneWinner(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t)
	req, v := goodRequest(t)
	id, _ := s.Create(ctx, req)
	code, err := s.Approve(ctx, id, "owner", []string{"acc-a"})
	if err != nil {
		t.Fatal(err)
	}
	var wins, used, other atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Consume(ctx, code, testClient, testRedirect, v)
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, ErrCodeUsed):
				used.Add(1)
			default:
				other.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("%d consumers won; want exactly 1 (used=%d other=%d)", wins.Load(), used.Load(), other.Load())
	}
	if other.Load() != 0 {
		t.Fatalf("%d consumers failed for another reason", other.Load())
	}
}

func TestRequestAndCodeExpiry(t *testing.T) {
	ctx := context.Background()
	s, clk, _ := newTestStore(t)

	// A code expires 60 seconds after approval.
	req, v := goodRequest(t)
	id, _ := s.Create(ctx, req)
	code, err := s.Approve(ctx, id, "owner", []string{"acc-a"})
	if err != nil {
		t.Fatal(err)
	}
	clk.advance(59 * time.Second)
	if _, err := s.Consume(ctx, code, testClient, testRedirect, v); err != nil {
		t.Fatalf("code rejected one second early: %v", err)
	}

	req2, v2 := goodRequest(t)
	id2, _ := s.Create(ctx, req2)
	code2, err := s.Approve(ctx, id2, "owner", []string{"acc-a"})
	if err != nil {
		t.Fatal(err)
	}
	clk.advance(61 * time.Second)
	if _, err := s.Consume(ctx, code2, testClient, testRedirect, v2); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired code: %v", err)
	}

	// A request expires 10 minutes after creation and cannot be approved later.
	req3, _ := goodRequest(t)
	id3, _ := s.Create(ctx, req3)
	clk.advance(10*time.Minute + time.Second)
	if _, err := s.Approve(ctx, id3, "owner", []string{"acc-a"}); !errors.Is(err, ErrExpired) {
		t.Fatalf("approving an expired request: %v", err)
	}
}

func TestMismatchesRejectedWithoutBurningCode(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t)
	req, v := goodRequest(t)
	id, _ := s.Create(ctx, req)
	code, err := s.Approve(ctx, id, "owner", []string{"acc-a"})
	if err != nil {
		t.Fatal(err)
	}
	wrongVerifier, _ := verifier(t)
	attempts := map[string]func() error{
		"wrong client": func() error {
			_, err := s.Consume(ctx, code, "other-client", testRedirect, v)
			return err
		},
		"wrong redirect": func() error {
			_, err := s.Consume(ctx, code, testClient, "https://client.example/callback/", v)
			return err
		},
		"http redirect": func() error {
			_, err := s.Consume(ctx, code, testClient, "http://client.example/callback", v)
			return err
		},
		"wrong verifier": func() error {
			_, err := s.Consume(ctx, code, testClient, testRedirect, wrongVerifier)
			return err
		},
		"short verifier": func() error {
			_, err := s.Consume(ctx, code, testClient, testRedirect, "short")
			return err
		},
		"verifier bad chars": func() error {
			_, err := s.Consume(ctx, code, testClient, testRedirect, v+"!")
			return err
		},
	}
	for name, attempt := range attempts {
		if err := attempt(); !errors.Is(err, ErrMismatch) {
			t.Fatalf("%s: %v, want ErrMismatch", name, err)
		}
	}
	// None of the failed attempts consumed the code.
	if _, err := s.Consume(ctx, code, testClient, testRedirect, v); err != nil {
		t.Fatalf("correct consumption after mismatches: %v", err)
	}
}

func TestMismatchErrorsAreIndistinguishable(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t)
	req, v := goodRequest(t)
	id, _ := s.Create(ctx, req)
	code, _ := s.Approve(ctx, id, "owner", []string{"acc-a"})
	wrong, _ := verifier(t)
	_, errClient := s.Consume(ctx, code, "other", testRedirect, v)
	_, errVerifier := s.Consume(ctx, code, testClient, testRedirect, wrong)
	if errClient == nil || errVerifier == nil || errClient.Error() != errVerifier.Error() {
		t.Fatalf("client and verifier mismatches are distinguishable: %v / %v", errClient, errVerifier)
	}
}

func TestAccountBindingIsExact(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t)
	req, v := goodRequest(t)
	id, _ := s.Create(ctx, req)
	code, err := s.Approve(ctx, id, "owner", []string{"acc-b", "acc-a"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.Consume(ctx, code, testClient, testRedirect, v)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Accounts) != 2 || g.Accounts[0] != "acc-b" || g.Accounts[1] != "acc-a" {
		t.Fatalf("accounts = %v; the approved set must be returned as approved", g.Accounts)
	}
	for _, unapproved := range []string{"acc-c", "*", "all"} {
		for _, a := range g.Accounts {
			if a == unapproved {
				t.Fatalf("unapproved account %q in grant", unapproved)
			}
		}
	}
}

func TestRestartPersistsRequestsApprovalsAndCodes(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "control.db")
	clk := &clock{t: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)}

	db1 := openDB(t, path)
	s1, err := newStore(ctx, db1, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	reqApproved, vApproved := goodRequest(t)
	idApproved, _ := s1.Create(ctx, reqApproved)
	codeApproved, err := s1.Approve(ctx, idApproved, "owner", []string{"acc-a"})
	if err != nil {
		t.Fatal(err)
	}
	reqPending, _ := goodRequest(t)
	idPending, _ := s1.Create(ctx, reqPending)
	if err := db1.Close(); err != nil {
		t.Fatal(err)
	}

	db2 := openDB(t, path)
	s2, err := newStore(ctx, db2, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	g, err := s2.Consume(ctx, codeApproved, testClient, testRedirect, vApproved)
	if err != nil || g.Owner != "owner" {
		t.Fatalf("approved code after restart: %+v, %v", g, err)
	}
	if _, err := s2.Approve(ctx, idPending, "owner", []string{"acc-a"}); err != nil {
		t.Fatalf("pending request after restart: %v", err)
	}
}

func TestExpiredCodeStaysRejectedAfterRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "control.db")
	clk := &clock{t: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)}
	db1 := openDB(t, path)
	s1, _ := newStore(ctx, db1, clk.now)
	req, v := goodRequest(t)
	id, _ := s1.Create(ctx, req)
	code, _ := s1.Approve(ctx, id, "owner", []string{"acc-a"})
	db1.Close()

	clk.advance(2 * time.Minute)
	db2 := openDB(t, path)
	s2, _ := newStore(ctx, db2, clk.now)
	if _, err := s2.Consume(ctx, code, testClient, testRedirect, v); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired code after restart: %v", err)
	}
}

func TestUsedCodeStaysUsedAfterRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "control.db")
	clk := &clock{t: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)}
	db1 := openDB(t, path)
	s1, _ := newStore(ctx, db1, clk.now)
	req, v := goodRequest(t)
	id, _ := s1.Create(ctx, req)
	code, _ := s1.Approve(ctx, id, "owner", []string{"acc-a"})
	if _, err := s1.Consume(ctx, code, testClient, testRedirect, v); err != nil {
		t.Fatal(err)
	}
	db1.Close()

	db2 := openDB(t, path)
	s2, _ := newStore(ctx, db2, clk.now)
	if _, err := s2.Consume(ctx, code, testClient, testRedirect, v); !errors.Is(err, ErrCodeUsed) {
		t.Fatalf("replay after restart: %v", err)
	}
}

func TestCreateValidatesRequest(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t)
	_, challenge := verifier(t)
	valid := Request{ClientID: testClient, RedirectURI: testRedirect, CodeChallenge: challenge, Scope: testScope, Resource: testResource}
	cases := map[string]func(r *Request){
		"empty client":        func(r *Request) { r.ClientID = "" },
		"client with space":   func(r *Request) { r.ClientID = "a b" },
		"http redirect":       func(r *Request) { r.RedirectURI = "http://client.example/cb" },
		"relative redirect":   func(r *Request) { r.RedirectURI = "/cb" },
		"redirect fragment":   func(r *Request) { r.RedirectURI = "https://client.example/cb#x" },
		"redirect userinfo":   func(r *Request) { r.RedirectURI = "https://u@client.example/cb" },
		"challenge too short": func(r *Request) { r.CodeChallenge = challenge[:40] },
		"challenge not b64":   func(r *Request) { r.CodeChallenge = challenge[:42] + "!" },
		"challenge padded":    func(r *Request) { r.CodeChallenge = challenge[:42] + "=" },
		"scope control":       func(r *Request) { r.Scope = "olist:read\nx" },
		"scope too long":      func(r *Request) { r.Scope = string(make([]byte, 600)) },
		"resource http":       func(r *Request) { r.Resource = "http://olist.example.com/mcp" },
		"resource query":      func(r *Request) { r.Resource = "https://olist.example.com/mcp?x=1" },
		"resource empty":      func(r *Request) { r.Resource = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := valid
			mutate(&r)
			if _, err := s.Create(ctx, r); err == nil {
				t.Fatal("invalid request accepted")
			}
		})
	}
	if _, err := s.Create(ctx, valid); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	// A loopback http origin is the local trial the server allows, so its
	// resource URL must be accepted too.
	loopback := valid
	loopback.Resource = "http://localhost:8095/mcp"
	if _, err := s.Create(ctx, loopback); err != nil {
		t.Fatalf("loopback http resource rejected: %v", err)
	}
}

func TestUnknownOrEmptyConsumeInputsRejected(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t)
	for _, args := range [][4]string{{"", testClient, testRedirect, "v"}, {"c", "", testRedirect, "v"}, {"c", testClient, "", "v"}} {
		if _, err := s.Consume(ctx, args[0], args[1], args[2], args[3]); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("args %q: %v", args, err)
		}
	}
	if _, err := s.Consume(ctx, "nonexistent", testClient, testRedirect, "x"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("unknown code: %v", err)
	}
}

func TestNewStoreRequiresDatabase(t *testing.T) {
	if _, err := Open(context.Background(), nil); err == nil {
		t.Fatal("nil database accepted")
	}
}
