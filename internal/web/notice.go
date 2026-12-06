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

// notices holds the text of each kind; name stands where the subject goes.
var notices = map[noticeKind]struct {
	tone, before string
	named        bool
	after        string
}{
	noticeAdded:          {"success", "", true, " added. Authorize it next."},
	noticeRenamed:        {"success", "Renamed to ", true, "."},
	noticeDisabled:       {"success", "", true, " disabled."},
	noticeEnabled:        {"success", "", true, " enabled."},
	noticeAuthorized:     {"success", "", true, " authorized."},
	noticeCredentials:    {"success", "Credentials saved.", false, ""},
	noticeBudget:         {"success", "Saved the Olist budget for ", true, "."},
	noticeSyncRetry:      {"success", "Requested a sync retry for ", true, "."},
	noticeDeleted:        {"success", "Account deleted.", false, ""},
	noticeAuthorizedOnce: {"destructive", "", true, " was authorized before, so you cannot delete it. Disable it instead."},
	noticeSignedOut:      {"success", "Signed out.", false, ""},
	noticeUnavailable:    {"destructive", "The account is no longer available.", false, ""},
	noticePermissions:    {"success", "Access of ", true, " saved."},
	noticeAccessRemoved:  {"success", "Access removed.", false, ""},
	noticeRate:           {"success", "Rate limit saved.", false, ""},
	noticeRevoked:        {"success", "", true, " revoked."},
	noticeAlreadyRevoked: {"destructive", "", true, " is revoked, so it cannot change."},
	noticeStale:          {"destructive", "This changed in the meantime. Check it and try again.", false, ""},
}

// noticeFor builds the text of a notice and names its subject in it. An unknown
// kind gives the empty notice.
func noticeFor(kind noticeKind, name string) notice {
	text := notices[kind]
	if !text.named {
		name = ""
	}
	return notice{text.tone, text.before, name, text.after}
}
