package web

import (
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
)

const loginLifetime = 10 * time.Minute

func (d dashboard) loginPage(w http.ResponseWriter, r *http.Request) {
	csrf := d.readCookie(r, "login")
	if csrf == "" {
		csrf = rand.Text()
	}
	d.writeCookie(w, "login", csrf, loginLifetime)
	render(w, r, http.StatusOK, signIn(d.base, csrf, ""))
}

func (d dashboard) login(w http.ResponseWriter, r *http.Request) {
	csrf := d.readCookie(r, "login")
	if !validForm(w, r, csrf) {
		return
	}
	password := []byte(r.PostForm.Get("password"))
	defer clear(password)
	token, err := d.users.Login(r.Context(), r.PostForm.Get("username"), password, d.readCookie(r, "session"), clientIP(r))
	switch {
	case errors.Is(err, admin.ErrLogin):
		csrf = rand.Text()
		d.writeCookie(w, "login", csrf, loginLifetime)
		render(w, r, http.StatusUnauthorized, signIn(d.base, csrf, "Incorrect username or password."))
	case errors.Is(err, admin.ErrLoginLimit):
		csrf = rand.Text()
		d.writeCookie(w, "login", csrf, loginLifetime)
		w.Header().Set("Retry-After", "2")
		render(w, r, http.StatusTooManyRequests, signIn(d.base, csrf, "Too many attempts. Try again in a few seconds."))
	case err != nil:
		serverError(w)
	default:
		d.writeCookie(w, "login", "", -1)
		d.writeCookie(w, "session", token, admin.SessionLifetime)
		http.Redirect(w, r, d.base+"/", http.StatusSeeOther)
	}
}

func (d dashboard) logout(w http.ResponseWriter, r *http.Request, current session) {
	if err := d.users.Logout(r.Context(), current.actor, current.token, clientIP(r)); err != nil {
		serverError(w)
		return
	}
	d.writeCookie(w, "session", "", -1)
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
	age := int(lifetime / time.Second)
	if lifetime < 0 {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: d.cookieName(kind), Value: value, Path: "/", MaxAge: age, Secure: d.secure, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

func clientIP(r *http.Request) netip.Addr {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	peer, _ := netip.ParseAddr(host)
	if peer.IsLoopback() {
		if address, err := netip.ParseAddr(r.Header.Get("CF-Connecting-IP")); err == nil && address.Zone() == "" {
			return address
		}
	}
	return peer
}
