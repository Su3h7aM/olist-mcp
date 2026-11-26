package web

import (
	"bytes"
	"errors"
	"net/http"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/a-h/templ"
)

const formLimit = 128 << 10

type dashboard struct {
	base   string
	secure bool
	users  *admin.Users
}

type session struct {
	actor string
	token string
	csrf  string
}

func New(base string, secure bool, users *admin.Users) http.Handler {
	d := dashboard{base: base, secure: secure, users: users}
	mux := http.NewServeMux()
	mux.Handle("GET /assets/", http.StripPrefix("/assets", assets()))
	mux.HandleFunc("GET /login", d.loginPage)
	mux.HandleFunc("POST /login", d.login)
	mux.HandleFunc("POST /logout", d.authenticated(d.logout))
	mux.HandleFunc("GET /{$}", d.authenticated(d.home))
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.StripPrefix(base, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		protected.ServeHTTP(w, r)
	}))
}

func isSafeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

func (d dashboard) authenticated(next func(http.ResponseWriter, *http.Request, session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := d.readCookie(r, "session")
		actor, err := d.users.Authenticate(r.Context(), token)
		if errors.Is(err, admin.ErrSession) {
			http.Redirect(w, r, d.base+"/login", http.StatusSeeOther)
			return
		}
		if err != nil {
			serverError(w)
			return
		}
		current := session{actor: actor, token: token, csrf: admin.SessionCSRF(token)}
		if !isSafeMethod(r.Method) && !validForm(w, r, current.csrf) {
			return
		}
		next(w, r, current)
	}
}

func (d dashboard) home(w http.ResponseWriter, r *http.Request, current session) {
	render(w, r, http.StatusOK, accountHome(d.base, current.csrf))
}

func validForm(w http.ResponseWriter, r *http.Request, expected string) bool {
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

func render(w http.ResponseWriter, r *http.Request, status int, page templ.Component) {
	var body bytes.Buffer
	if err := page.Render(r.Context(), &body); err != nil {
		serverError(w)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = body.WriteTo(w)
}

func serverError(w http.ResponseWriter) {
	http.Error(w, "The dashboard is unavailable", http.StatusInternalServerError)
}
