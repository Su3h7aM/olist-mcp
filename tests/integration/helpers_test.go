//go:build integration

package integration

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// must1 unwraps a call that returns a value and an error: must1(f())(t).
func must1[T any](v T, err error) func(testing.TB) T {
	return func(t testing.TB) T {
		t.Helper()
		must(t, err)
		return v
	}
}

func execSQL(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	must1(pool.Exec(t.Context(), sql, args...))(t)
}

// queryValue returns the one column of the one row of a query.
func queryValue[T any](t *testing.T, pool *pgxpool.Pool, sql string, args ...any) (v T) {
	t.Helper()
	must(t, pool.QueryRow(t.Context(), sql, args...).Scan(&v))
	return v
}

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	must(t, os.WriteFile(path, []byte(content), 0600))
	return path
}

// reserve takes the revision of a new observation.
func reserve(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	return must1(replica.ReserveRevision(t.Context(), pool))(t)
}

func inTx(t *testing.T, pool *pgxpool.Pool, apply func(ctx context.Context, tx pgx.Tx) error) {
	t.Helper()
	ctx := t.Context()
	must(t, pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return apply(ctx, tx) }))
}

// observe reserves a revision and runs one writer in its own transaction, the
// way the sync runs it.
func observe(t *testing.T, pool *pgxpool.Pool, apply func(ctx context.Context, tx pgx.Tx, revision int64) error) int64 {
	t.Helper()
	revision := reserve(t, pool)
	inTx(t, pool, func(ctx context.Context, tx pgx.Tx) error { return apply(ctx, tx, revision) })
	return revision
}

// storeDetail returns the detail store of a registered resource.
func storeDetail(t *testing.T, resource string) func(context.Context, replica.Tx, string, int64, int64, []byte) error {
	t.Helper()
	spec, ok := replica.ResourceByName(resource)
	if !ok || spec.Detail.Store == nil {
		t.Fatalf("%s has no detail store", resource)
	}
	return spec.Detail.Store
}

// recordDetail records one detail answer as a read-through does.
func recordDetail(t *testing.T, pool *pgxpool.Pool, account, operation string, id int64, body string) {
	t.Helper()
	reader := replicasync.NewReadThrough(pool)
	revision := must1(reader.Reserve(t.Context()))(t)
	must(t, reader.Record(t.Context(), account, operation, id, revision, nil, []byte(body)))
}

// enqueueSync queues the list job of a resource, as the schedule does.
func enqueueSync(t *testing.T, pool *pgxpool.Pool, resource replica.Resource, account string) int64 {
	t.Helper()
	kind := replicasync.JobKind(resource)
	return must1(jobs.NewQueue(pool).Enqueue(t.Context(), jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: kind}))(t)
}

func answer(body string) *olist.Response {
	return &olist.Response{Status: http.StatusOK, Body: []byte(body)}
}

// credential creates a partner credential with grants on the accounts.
func (e *env) credential(name string, accounts []string, grants ...storage.ModuleGrant) admin.CreatedCredential {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	created := must1(e.creds.Create(ctx, admin.Actor{}, name))(e.t)
	must(e.t, e.creds.SetPermissions(ctx, admin.Actor{}, created.Credential.ID, accounts, grants))
	e.tokens = append(e.tokens, created.Token)
	return created
}

// dashboardFormRequest is a form request to the web listener. A session adds its
// cookie and, to a form, its CSRF token.
func (i *instance) dashboardFormRequest(ctx context.Context, method, path, session string, form url.Values) *http.Request {
	i.env.t.Helper()
	if session != "" && form != nil {
		form.Set("csrf", admin.SessionCSRF(session))
	}
	req := must1(http.NewRequestWithContext(ctx, method, i.callback+path, strings.NewReader(form.Encode())))(i.env.t)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if session != "" {
		req.AddCookie(&http.Cookie{Name: "gateway_session", Value: session})
	}
	return req
}

// submit sends a dashboard form of a session and returns the whole answer.
func (i *instance) submit(method, path, session string, form url.Values) response {
	i.env.t.Helper()
	res := must1(client.Do(i.dashboardFormRequest(i.env.t.Context(), method, path, session, form)))(i.env.t)
	defer res.Body.Close()
	body := must1(io.ReadAll(res.Body))(i.env.t)
	return response{status: res.StatusCode, header: res.Header, body: string(body)}
}

// setCookie returns the cookie of this name that the answer sets, if any.
func setCookie(res *http.Response, name string) *http.Cookie {
	for _, cookie := range res.Cookies() {
		if cookie.Name == name && cookie.MaxAge > 0 {
			return cookie
		}
	}
	return nil
}

// shownToken reads the token of a new credential from the one page that has it.
func (e *env) shownToken(body string) string {
	e.t.Helper()
	found := regexp.MustCompile(`>(olgw_[A-Za-z0-9_-]+)</code>`).FindStringSubmatch(body)
	if found == nil {
		e.t.Fatal("no token in the answer")
	}
	e.tokens = append(e.tokens, found[1])
	return found[1]
}

// multipartForm builds a form with one file and the given fields.
func multipartForm(t *testing.T, file, content string, fields map[string]string) (body, contentType string) {
	t.Helper()
	var buffer bytes.Buffer
	form := multipart.NewWriter(&buffer)
	part := must1(form.CreateFormFile(file, file))(t)
	must1(io.WriteString(part, content))(t)
	for name, value := range fields {
		must(t, form.WriteField(name, value))
	}
	must(t, form.Close())
	return buffer.String(), form.FormDataContentType()
}
