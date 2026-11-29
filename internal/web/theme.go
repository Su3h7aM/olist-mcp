package web

import (
	"context"
	"net/http"
	"net/url"

	"github.com/Su3h7aM/olist-mcp/internal/web/components"
)

type themeKey struct{}

type themeForm struct {
	csrf, next string
	login      bool
}

const themeFormID = "theme-form"

func (form themeForm) action(base string) string {
	if form.login {
		return base + "/theme?from=login"
	}
	return base + "/theme"
}

func (d dashboard) setTheme(w http.ResponseWriter, r *http.Request) {
	if !validForm(w, r, d.readCookie(r, "login")) {
		return
	}
	choice := components.Theme(r.PostForm.Get("theme"))
	cookie := http.Cookie{Name: components.ThemeCookie, Value: string(choice), Path: "/", SameSite: http.SameSiteLaxMode, Secure: d.secure}
	switch choice {
	case components.ThemeLight, components.ThemeDark:
		cookie.MaxAge = components.ThemeMaxAge
	case components.ThemeSystem:
		cookie.MaxAge = -1
	default:
		http.Error(w, "Unknown theme.", http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &cookie)
	next := d.returnPath(r.PostForm.Get(returnField))
	if r.URL.Query().Get("from") == "login" {
		next = d.base + "/login?" + url.Values{returnField: {next}}.Encode()
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// withTheme keeps the theme of the request for the layout. An absent or
// unknown choice follows the system.
func withTheme(r *http.Request) *http.Request {
	cookie, err := r.Cookie(components.ThemeCookie)
	if err != nil {
		return r
	}
	switch theme := components.Theme(cookie.Value); theme {
	case components.ThemeLight, components.ThemeDark:
		return r.WithContext(context.WithValue(r.Context(), themeKey{}, theme))
	}
	return r
}

func themeOf(ctx context.Context) components.Theme {
	if theme, ok := ctx.Value(themeKey{}).(components.Theme); ok {
		return theme
	}
	return components.ThemeSystem
}
