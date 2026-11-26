package web

import (
	"net/http"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// A notice is a one-time message for the next page. The cookie holds only
// the notice kind and the account slug; the page builds the text, so a
// reload or a forged cookie can show no other text. The text is before, the
// account name, then after; the toast shortens a long name.
type notice struct {
	tone                string
	before, name, after string
}

func (n notice) empty() bool { return n.before == "" && n.name == "" && n.after == "" }

func (n notice) text() string { return n.before + n.name + n.after }

type noticeKind string

const (
	noticeAdded          noticeKind = "added"
	noticeRenamed        noticeKind = "renamed"
	noticeDisabled       noticeKind = "disabled"
	noticeEnabled        noticeKind = "enabled"
	noticeAuthorized     noticeKind = "authorized"
	noticeCredentials    noticeKind = "credentials"
	noticeDeleted        noticeKind = "deleted"
	noticeAuthorizedOnce noticeKind = "authorizedonce"
	noticeSignedOut      noticeKind = "signedout"
	noticeUnavailable    noticeKind = "unavailable"
	noticeLifetime                  = time.Minute
	noticeSeparator                 = "."
	noticeCookie                    = "notice"
)

func (d dashboard) setNotice(w http.ResponseWriter, kind noticeKind, slug string) {
	// Lax, not Strict: the OAuth callback sets it on a navigation that comes
	// from the provider.
	d.writeCookieSameSite(w, noticeCookie, string(kind)+noticeSeparator+slug, noticeLifetime, http.SameSiteLaxMode)
}

// takeNotice reads and clears the notice.
func (d dashboard) takeNotice(w http.ResponseWriter, r *http.Request, list []storage.AccountSummary) notice {
	value := d.readCookie(r, noticeCookie)
	if value == "" {
		return notice{}
	}
	d.writeCookieSameSite(w, noticeCookie, "", -1, http.SameSiteLaxMode)
	kind, slug, _ := strings.Cut(value, noticeSeparator)
	return noticeFor(noticeKind(kind), slug, list)
}

// noticeFor builds the text of a notice and names the account in it.
func noticeFor(kind noticeKind, slug string, list []storage.AccountSummary) notice {
	name := slug
	for _, account := range list {
		if account.Slug == slug {
			name = account.Name
		}
	}
	switch kind {
	case noticeAdded:
		return notice{"success", "", name, " added. Authorize it next."}
	case noticeRenamed:
		return notice{"success", "Renamed to ", name, "."}
	case noticeDisabled:
		return notice{"success", "", name, " disabled."}
	case noticeEnabled:
		return notice{"success", "", name, " enabled."}
	case noticeAuthorized:
		return notice{"success", "", name, " authorized."}
	case noticeCredentials:
		return notice{"success", "Credentials saved.", "", ""}
	case noticeDeleted:
		return notice{"success", "Account deleted.", "", ""}
	case noticeAuthorizedOnce:
		return notice{"destructive", "", name, " was authorized before, so you cannot delete it. Disable it instead."}
	case noticeSignedOut:
		return notice{"success", "Signed out.", "", ""}
	case noticeUnavailable:
		return notice{"destructive", "The account is no longer available.", "", ""}
	}
	return notice{}
}
