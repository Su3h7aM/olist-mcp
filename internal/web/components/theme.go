package components

// Theme is the color theme that the operator chose. System follows the
// preference of the device through CSS.
type Theme string

const (
	ThemeSystem Theme = "system"
	ThemeLight  Theme = "light"
	ThemeDark   Theme = "dark"
)

// ThemeCookie holds the choice. assets/theme.js writes it and the server reads
// it, so every page arrives in its theme.
const ThemeCookie = "gateway_theme"

// ColorScheme is the color-scheme value of the theme. The browser paints a new
// page in it before the stylesheet applies.
func (t Theme) ColorScheme() string {
	if t == ThemeSystem {
		return "light dark"
	}
	return string(t)
}
