package web

import (
	"bytes"
	"context"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/a-h/templ"
)

const (
	formLimit       = 128 << 10
	defaultStateTTL = 10 * time.Minute
)

type dashboard struct {
	base          string
	consentOrigin string
	secure        bool
	stateTTL      time.Duration
	users         *admin.Users
	accounts      *admin.Accounts
	credentials   *admin.Credentials
	activity      *admin.Activity
	sync          *admin.Sync
	stopping      <-chan struct{}
	liveInterval  time.Duration
}

type session struct {
	actor string
	token string
	csrf  string
}

type Options struct {
	Base          string
	ConsentOrigin string
	Secure        bool
	StateTTL      time.Duration
	Users         *admin.Users
	Accounts      *admin.Accounts
	Credentials   *admin.Credentials
	Activity      *admin.Activity
	Sync          *admin.Sync
	// Stopping is closed when the server stops, so that live views end. It may
	// be nil.
	Stopping <-chan struct{}
	// LiveInterval is how often a live view looks for new requests; zero
	// selects the default.
	LiveInterval time.Duration
}

func New(options Options) http.Handler {
	stateTTL := options.StateTTL
	if stateTTL <= 0 {
		stateTTL = defaultStateTTL
	}
	d := dashboard{base: options.Base, consentOrigin: options.ConsentOrigin, secure: options.Secure, stateTTL: stateTTL, users: options.Users, accounts: options.Accounts, credentials: options.Credentials, activity: options.Activity, sync: options.Sync, stopping: options.Stopping, liveInterval: options.LiveInterval}
	if d.liveInterval <= 0 {
		d.liveInterval = liveInterval
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /assets", http.NotFound)
	mux.Handle("GET /assets/", http.StripPrefix("/assets", assets()))
	mux.HandleFunc("GET /login", d.open(d.loginPage))
	mux.HandleFunc("POST /login", d.open(d.login))
	mux.HandleFunc("POST /theme", d.setTheme)
	mux.HandleFunc("POST /logout", d.authenticated(d.logout))
	mux.HandleFunc("GET /{$}", d.authenticated(d.home))
	mux.HandleFunc("GET /add", d.authenticated(d.addPage))
	mux.HandleFunc("GET /accounts/live", d.passive(live(d.accountsLive)))
	mux.HandleFunc("GET /accounts/{slug}", d.authenticated(d.accountPage))
	mux.HandleFunc("POST /accounts", d.authenticated(d.addAccount))
	mux.HandleFunc("POST /accounts/{slug}/rename", d.authenticated(d.renameAccount))
	mux.HandleFunc("POST /accounts/{slug}/budget", d.authenticated(d.editBudget))
	mux.HandleFunc("POST /accounts/{slug}/budget/rows", d.authenticated(d.budgetRows))
	mux.HandleFunc("POST /accounts/{slug}/budget/preview", d.authenticated(d.previewBudget))
	mux.HandleFunc("POST /accounts/{slug}/disable", d.authenticated(d.disableAccount))
	mux.HandleFunc("POST /accounts/{slug}/enable", d.authenticated(d.enableAccount))
	mux.HandleFunc("POST /accounts/{slug}/authorize", d.authenticated(d.authorizeAccount))
	mux.HandleFunc("POST /accounts/{slug}/credentials", d.authenticated(d.editCredentials))
	mux.HandleFunc("POST /accounts/{slug}/delete", d.authenticated(d.deleteAccount))
	mux.HandleFunc("GET /sync", d.authenticated(d.syncPage))
	mux.HandleFunc("GET /sync/live", d.passive(live(d.syncLive)))
	mux.HandleFunc("GET /sync/{slug}", d.authenticated(d.syncDetailPage))
	mux.HandleFunc("POST /sync/{slug}/retry", d.authenticated(d.retryUnavailableResource))
	mux.HandleFunc("GET /sync/{slug}/live", d.passive(live(d.syncDetailLive)))
	mux.HandleFunc("GET /credentials", d.authenticated(d.credentialsHome))
	mux.HandleFunc("GET /credentials/add", d.authenticated(d.addCredentialPage))
	mux.HandleFunc("GET /credentials/live", d.passive(live(d.credentialsLive)))
	mux.HandleFunc("POST /credentials", d.authenticated(d.createCredential))
	mux.HandleFunc("GET /credentials/{id}", d.authenticated(d.credentialPage))
	mux.HandleFunc("POST /credentials/{id}/rate", d.authenticated(d.setRate))
	mux.HandleFunc("POST /credentials/{id}/revoke", d.authenticated(d.revokeCredential))
	mux.HandleFunc("GET /credentials/{id}/permissions", d.authenticated(d.permissionsPage))
	mux.HandleFunc("POST /credentials/{id}/permissions", d.authenticated(d.savePermissions))
	mux.HandleFunc("POST /credentials/{id}/permissions/check", d.authenticated(d.checkPermissions))
	mux.HandleFunc("POST /credentials/{id}/accounts/{slug}/remove", d.authenticated(d.removeAccess))
	mux.HandleFunc("GET /log", d.authenticated(d.logPage))
	mux.HandleFunc("GET /log/stream", d.authenticated(d.logStream))
	mux.HandleFunc("GET /log/live", d.passive(live(d.logLive)))
	mux.HandleFunc("GET /log/{id}", d.authenticated(d.logEntryPage))
	mux.HandleFunc("GET /usage", d.authenticated(d.usagePage))
	mux.HandleFunc("GET /usage/live", d.passive(live(d.usageLive)))
	mux.HandleFunc("GET /audit", d.authenticated(d.auditPage))
	mux.HandleFunc("GET /audit/live", d.passive(live(d.auditLive)))
	mux.HandleFunc("GET /oauth/callback", d.open(d.callback))
	mux.HandleFunc("/", d.notFound)
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.StripPrefix(d.base, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("CDN-Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", pagePolicy)
		protected.ServeHTTP(w, withAddress(withTheme(r), d.base))
	}))
}

func isSafeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// handler is a route of a signed-in operator. The error it returns answers the
// request: errNoPage is the page that is not found, and anything else, also a
// storage miss of an internal write, is a failure of the dashboard.
type handler func(http.ResponseWriter, *http.Request, session) error

// errNoPage answers a request whose route names a record that does not exist.
var errNoPage = errors.New("web: no such page")

// routeMiss turns the miss of a lookup of the record that the route names into
// errNoPage. Only such a lookup may use it.
func routeMiss(err error) error {
	if errors.Is(err, storage.ErrNotFound) {
		return errNoPage
	}
	return err
}

func (d dashboard) answer(w http.ResponseWriter, r *http.Request, err error) {
	var status statusError
	switch {
	case err == nil:
	case errors.Is(err, errNoPage):
		d.notFound(w, r)
	case errors.Is(err, admin.ErrCredentialRevoked):
		d.answer(w, r, d.finishChange(w, r, err, d.credentialEnd("", r.PathValue("id"))))
	case errors.As(err, &status) && status.text == "":
		w.WriteHeader(status.status)
	case errors.As(err, &status):
		http.Error(w, status.text, status.status)
	default:
		serverError(w, r, err)
	}
}

// open is a route that needs no session.
func (d dashboard) open(next func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { d.answer(w, r, next(w, r)) }
}

func (d dashboard) authenticated(next handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		current, err := d.authenticate(r)
		if errors.Is(err, admin.ErrSession) {
			d.signInFirst(w, r)
			return
		}
		if err != nil {
			serverError(w, r, err)
			return
		}
		if !isSafeMethod(r.Method) && !validForm(w, r, current.csrf) {
			return
		}
		// Every page of a signed-in operator runs Datastar.
		d.datastarPolicy(w)
		d.answer(w, r, next(w, r, current))
	}
}

func (d dashboard) authenticate(r *http.Request) (session, error) {
	token := d.readCookie(r, "session")
	actor, err := d.users.Authenticate(r.Context(), token)
	if err != nil {
		return session{}, err
	}
	return session{actor: actor, token: token, csrf: admin.SessionCSRF(token)}, nil
}

// session reports the signed-in operator of a page that does not require one.
func (d dashboard) session(r *http.Request) (session, bool) {
	current, err := d.authenticate(r)
	return current, err == nil
}

func validForm(w http.ResponseWriter, r *http.Request, expected string) bool {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if strings.HasPrefix(mediaType, "multipart/") {
		http.Error(w, "Use a URL-encoded form (application/x-www-form-urlencoded).", http.StatusUnsupportedMediaType)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return false
	}
	if !admin.ValidCSRF(expected, r.PostForm.Get("csrf")) {
		http.Error(w, "Invalid form token", http.StatusForbidden)
		return false
	}
	return true
}

// render writes a page: the document, or for a navigation the parts of it that
// change. A navigation answers 200, because Datastar patches nothing else.
func render(w http.ResponseWriter, r *http.Request, status int, page templ.Component) error {
	if mode := navigation(r); mode != "" {
		renderInPlace(w, r, mode, page)
		return nil
	}
	var body bytes.Buffer
	if err := page.Render(r.Context(), &body); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = body.WriteTo(w)
	return nil
}

// notFound keeps the signed-in header when the request has a session. A row
// that opens a detail that is gone goes to this page.
func (d dashboard) notFound(w http.ResponseWriter, r *http.Request) {
	if datastarRequest(r) && r.Method == http.MethodGet && navigation(r) == "" {
		goTo(w, r, d.base+r.URL.EscapedPath())
		return
	}
	page := Page{Title: "Page not found", Content: notFound(d.base), base: d.base}
	if current, ok := d.session(r); ok {
		page.csrf, page.interactive = current.csrf, true
		d.datastarPolicy(w)
	} else if isSafeMethod(r.Method) {
		page.themeForm = themeForm{csrf: d.loginFormToken(w, r), next: addressOf(r.Context())}
	}
	d.answer(w, r, render(w, r, http.StatusNotFound, layout(page)))
}

// statusClientClosedRequest is the status of a request that its caller left.
// HTTP defines none and nobody receives it; the value follows nginx and keeps
// these requests apart from failures in the log and the metrics.
const statusClientClosedRequest = 499

// serverError answers a request that err stopped. A request that stopped only
// because its caller left is no failure of the dashboard. Every other error is
// one, also when the caller is gone.
func serverError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.Canceled) && errors.Is(r.Context().Err(), context.Canceled) {
		w.WriteHeader(statusClientClosedRequest)
		return
	}
	http.Error(w, "The dashboard is unavailable", http.StatusInternalServerError)
}
