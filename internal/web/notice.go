package web

import (
	"net/http"
	"strings"
	"time"
)

// A notice is a one-time message for the next page. The cookie holds only
// the notice kind and the ID of its subject (an account slug or a credential
// ID); the page builds the text, so a reload or a forged cookie can show no
// other text. The text is before, the name of the subject, then after; the
// toast shortens a long name.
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
	noticeBudget         noticeKind = "budget"
	noticeSyncRetry      noticeKind = "syncretry"
	noticeDeleted        noticeKind = "deleted"
	noticeAuthorizedOnce noticeKind = "authorizedonce"
	noticeSignedOut      noticeKind = "signedout"
	noticeUnavailable    noticeKind = "unavailable"
	noticePermissions    noticeKind = "permissions"
	noticeAccessRemoved  noticeKind = "accessremoved"
	noticeRate           noticeKind = "rate"
	noticeRevoked        noticeKind = "revoked"
	noticeAlreadyRevoked noticeKind = "alreadyrevoked"
	noticeStale          noticeKind = "stale"
	noticeLifetime                  = time.Minute
	noticeSeparator                 = "."
	noticeCookie                    = "notice"
)

func (d dashboard) setNotice(w http.ResponseWriter, kind noticeKind, subject string) {
	// Lax, not Strict: the OAuth callback sets it on a navigation that comes
	// from the provider.
	d.writeCookieSameSite(w, noticeCookie, string(kind)+noticeSeparator+subject, noticeLifetime, http.SameSiteLaxMode)
}

// takeNotice reads and clears the notice. nameOf names its subject; it is nil
// on a page that knows no subject.
func (d dashboard) takeNotice(w http.ResponseWriter, r *http.Request, nameOf func(string) string) notice {
	value := d.readCookie(r, noticeCookie)
	if value == "" {
		return notice{}
	}
	d.writeCookieSameSite(w, noticeCookie, "", -1, http.SameSiteLaxMode)
	kind, subject, _ := strings.Cut(value, noticeSeparator)
	name := ""
	if nameOf != nil {
		name = nameOf(subject)
	}
	return noticeFor(noticeKind(kind), name)
}

// noticeFor builds the text of a notice and names its subject in it.
func noticeFor(kind noticeKind, name string) notice {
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
	case noticeBudget:
		return notice{"success", "Saved the Olist budget for ", name, "."}
	case noticeSyncRetry:
		return notice{"success", "Requested a sync retry for ", name, "."}
	case noticeDeleted:
		return notice{"success", "Account deleted.", "", ""}
	case noticeAuthorizedOnce:
		return notice{"destructive", "", name, " was authorized before, so you cannot delete it. Disable it instead."}
	case noticeSignedOut:
		return notice{"success", "Signed out.", "", ""}
	case noticeUnavailable:
		return notice{"destructive", "The account is no longer available.", "", ""}
	case noticePermissions:
		return notice{"success", "Access of ", name, " saved."}
	case noticeAccessRemoved:
		return notice{"success", "Access removed.", "", ""}
	case noticeRate:
		return notice{"success", "Rate limit saved.", "", ""}
	case noticeRevoked:
		return notice{"success", "", name, " revoked."}
	case noticeAlreadyRevoked:
		return notice{"destructive", "", name, " is revoked, so it cannot change."}
	case noticeStale:
		return notice{"destructive", "This changed in the meantime. Check it and try again.", "", ""}
	}
	return notice{}
}
