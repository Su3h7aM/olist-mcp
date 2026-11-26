package web

import (
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/server"
)

const loginLifetime = 10 * time.Minute

// loginPage sends a signed-in operator to the dashboard. After Sign out it
// says so once.
func (d dashboard) loginPage(w http.ResponseWriter, r *http.Request) {
	if _, ok := d.session(r); ok {
		http.Redirect(w, r, d.base+"/", http.StatusSeeOther)
		return
	}
	csrf := d.readCookie(r, "login")
	if csrf == "" {
		csrf = rand.Text()
	}
	d.writeCookie(w, "login", csrf, loginLifetime)
	note := d.takeNotice(w, r, nil)
	render(w, r, http.StatusOK, signIn(d.base, csrf, "", "", note))
}

func (d dashboard) login(w http.ResponseWriter, r *http.Request) {
	csrf := d.readCookie(r, "login")
	if !validForm(w, r, csrf) {
		return
	}
	password := []byte(r.PostForm.Get("password"))
	defer clear(password)
	if strings.TrimSpace(r.PostForm.Get("username")) == "" || len(password) == 0 {
		// An empty form is not a failed login: say what is missing and
		// leave the login limit alone.
		render(w, r, http.StatusBadRequest, signIn(d.base, csrf, r.PostForm.Get("username"), "Enter your username and password.", notice{}))
		return
	}
	token, err := d.users.Login(r.Context(), r.PostForm.Get("username"), password, d.readCookie(r, "session"), server.WebClientIP(r))
	switch {
	case errors.Is(err, admin.ErrLogin):
		csrf = rand.Text()
		d.writeCookie(w, "login", csrf, loginLifetime)
		render(w, r, http.StatusUnauthorized, signIn(d.base, csrf, r.PostForm.Get("username"), "Incorrect username or password.", notice{}))
	case errors.Is(err, admin.ErrLoginLimit):
		csrf = rand.Text()
		d.writeCookie(w, "login", csrf, loginLifetime)
		w.Header().Set("Retry-After", "2")
		render(w, r, http.StatusTooManyRequests, signIn(d.base, csrf, r.PostForm.Get("username"), "Too many attempts. Try again in a few seconds.", notice{}))
	case err != nil:
		serverError(w)
	default:
		d.writeCookie(w, "login", "", -1)
		d.writeCookie(w, "session", token, admin.SessionLifetime)
		http.Redirect(w, r, d.base+"/", http.StatusSeeOther)
	}
}

func (d dashboard) logout(w http.ResponseWriter, r *http.Request, current session) {
	if err := d.users.Logout(r.Context(), current.actor, current.token, server.WebClientIP(r)); err != nil {
		serverError(w)
		return
	}
	d.writeCookie(w, "session", "", -1)
	d.setNotice(w, noticeSignedOut, "")
	http.Redirect(w, r, d.base+"/login", http.StatusSeeOther)
}

func (d dashboard) cookieName(kind string) string {
	if d.secure {
		return "__Host-gateway_" + kind
	}
	return "gateway_" + kind
}

func (d dashboard) readCookie(r *http.Request, kind string) string {
	cookie, err := r.Cookie(d.cookieName(kind))
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (d dashboard) writeCookie(w http.ResponseWriter, kind, value string, lifetime time.Duration) {
	d.writeCookieSameSite(w, kind, value, lifetime, http.SameSiteStrictMode)
}

func (d dashboard) writeCookieSameSite(w http.ResponseWriter, kind, value string, lifetime time.Duration, sameSite http.SameSite) {
	age := int(lifetime / time.Second)
	if lifetime < 0 {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: d.cookieName(kind), Value: value, Path: "/", MaxAge: age, Secure: d.secure, HttpOnly: true, SameSite: sameSite})
}

func (d dashboard) oauthCookieName() string {
	if d.secure {
		return "__Secure-gateway_oauth"
	}
	return "gateway_oauth"
}

func (d dashboard) callbackPath() string {
	return d.base + "/oauth/callback"
}

func (d dashboard) readOAuthCookie(r *http.Request) string {
	cookie, err := r.Cookie(d.oauthCookieName())
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (d dashboard) writeOAuthCookie(w http.ResponseWriter, value string, lifetime time.Duration) {
	age := int(lifetime / time.Second)
	if lifetime < 0 {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     d.oauthCookieName(),
		Value:    value,
		Path:     d.callbackPath(),
		MaxAge:   age,
		Secure:   d.secure,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}
