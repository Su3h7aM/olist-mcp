package web

import (
	"context"
	"net/http"

	"github.com/Su3h7aM/olist-mcp/internal/web/components"
)

type themeKey struct{}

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
