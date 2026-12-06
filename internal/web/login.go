package web

import (
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/server"
)

const loginLifetime = 10 * time.Minute

// returnField names the page to show after a sign-in, in the address of the
// sign-in page and in its form.
const returnField = "next"

// signInFirst sends a request without a session to the sign-in page. A page
// that the operator asked for comes back after it. For a Datastar request the
// browser adds the page that it shows (followGoto).
func (d dashboard) signInFirst(w http.ResponseWriter, r *http.Request) {
	target := d.base + "/login"
	if r.Method == http.MethodGet && !datastarRequest(r) {
		if address := addressOf(r.Context()); address != d.base+"/" {
			target += "?" + url.Values{returnField: {address}}.Encode()
		}
	}
	goTo(w, r, target)
}

// returnPath is the page of the dashboard that a sign-in leads to: address when
// it is one, and else the first page. Only a path of this dashboard passes, so
// a link cannot send the operator elsewhere after the sign-in.
func (d dashboard) returnPath(address string) string {
	home := d.base + "/"
	// A browser reads a backslash as a slash, and "//" starts a host.
	if !strings.HasPrefix(address, home) || strings.HasPrefix(address, "//") || strings.Contains(address, `\`) {
		return home
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.IsAbs() || parsed.Host != "" {
		return home
	}
	// The browser resolves "..", also when it is encoded.
	cleaned := path.Clean(parsed.Path)
	if !strings.HasPrefix(cleaned+"/", home) {
		return home
	}
	// A stream or a poll is data of a page, not a page.
	route := strings.TrimPrefix(cleaned, d.base)
	if strings.HasSuffix(route, "/live") {
		return home
	}
	switch route {
	case "/login", "/logout", "/oauth/callback", "/log/stream":
		return home
	}
	return address
}

// loginPage sends a signed-in operator to the dashboard. After Sign out it
// says so once.
func (d dashboard) loginPage(w http.ResponseWriter, r *http.Request) error {
	next := d.returnPath(r.URL.Query().Get(returnField))
	if _, ok := d.session(r); ok {
		http.Redirect(w, r, next, http.StatusSeeOther)
		return nil
	}
	csrf := d.loginFormToken(w, r)
	note := d.takeNotice(w, r, nil)
	return d.showSignIn(w, r, http.StatusOK, csrf, next, "", "", note)
}

func (d dashboard) showSignIn(w http.ResponseWriter, r *http.Request, status int, csrf, next, username, problem string, note notice) error {
	return render(w, r, status, layout(Page{
		Title: "Sign in", base: d.base, themeForm: themeForm{csrf: csrf, next: next, login: true},
		Content: signIn(d.base, csrf, next, username, problem, note),
	}))
}

func (d dashboard) loginFormToken(w http.ResponseWriter, r *http.Request) string {
	csrf := d.readCookie(r, "login")
	if csrf == "" {
		csrf = rand.Text()
	}
	d.writeCookie(w, "login", csrf, loginLifetime)
	return csrf
}

func (d dashboard) login(w http.ResponseWriter, r *http.Request) error {
	csrf := d.readCookie(r, "login")
	if !validForm(w, r, csrf) {
		return nil
	}
	next, username := d.returnPath(r.PostForm.Get(returnField)), r.PostForm.Get("username")
	password := []byte(r.PostForm.Get("password"))
	defer clear(password)
	problem := func(status int, text string) error {
		return d.showSignIn(w, r, status, csrf, next, username, text, notice{})
	}
	if strings.TrimSpace(username) == "" || len(password) == 0 {
		// An empty form is not a failed login: say what is missing and
		// leave the login limit alone.
		return problem(http.StatusBadRequest, "Enter your username and password.")
	}
	token, err := d.users.Login(r.Context(), username, password, d.readCookie(r, "session"), server.WebClientIP(r))
	switch {
	case errors.Is(err, admin.ErrLogin), errors.Is(err, admin.ErrLoginLimit):
		csrf = rand.Text()
		d.writeCookie(w, "login", csrf, loginLifetime)
		if errors.Is(err, admin.ErrLogin) {
			return problem(http.StatusUnauthorized, "Incorrect username or password.")
		}
		w.Header().Set("Retry-After", "2")
		return problem(http.StatusTooManyRequests, "Too many attempts. Try again in a few seconds.")
	case err != nil:
		return err
	}
	d.writeCookie(w, "login", "", -1)
	d.writeCookie(w, "session", token, admin.SessionLifetime)
	http.Redirect(w, r, next, http.StatusSeeOther)
	return nil
}

func (d dashboard) logout(w http.ResponseWriter, r *http.Request, current session) error {
	if err := d.users.Logout(r.Context(), current.actor, current.token, server.WebClientIP(r)); err != nil {
		return err
	}
	d.writeCookie(w, "session", "", -1)
	d.setNotice(w, noticeSignedOut, "")
	http.Redirect(w, r, d.base+"/login", http.StatusSeeOther)
	return nil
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
