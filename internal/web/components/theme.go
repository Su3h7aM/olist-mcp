package components

import "strconv"

// Theme is the color theme that the operator chose. System follows the
// preference of the device through CSS.
type Theme string

const (
	ThemeSystem Theme = "system"
	ThemeLight  Theme = "light"
	ThemeDark   Theme = "dark"
)

const (
	ThemeCookie = "gateway_theme"
	ThemeMaxAge = 365 * 24 * 60 * 60
)

var changeTheme = "const theme = el.dataset.themeChoice; " +
	"document.cookie = '" + ThemeCookie + "=' + theme + '; Path=/; Max-Age=' + (theme === 'system' ? 0 : " + strconv.Itoa(ThemeMaxAge) + ") + '; SameSite=Lax' + (location.protocol === 'https:' ? '; Secure' : ''); " +
	"document.documentElement.dataset.theme = theme; document.querySelector('meta[name=color-scheme]').content = theme === 'system' ? 'light dark' : theme; " +
	"for (const choice of document.querySelectorAll('[data-theme-choice]')) choice.setAttribute('aria-pressed', String(choice.dataset.themeChoice === theme)); " +
	"el.closest('details')?.removeAttribute('open')"

// ColorScheme is the color-scheme value of the theme. The browser paints a new
// page in it before the stylesheet applies.
func (t Theme) ColorScheme() string {
	if t == ThemeSystem {
		return "light dark"
	}
	return string(t)
}
