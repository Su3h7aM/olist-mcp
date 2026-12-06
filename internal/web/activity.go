package web

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/starfederation/datastar-go/datastar"
)

// defaultUsagePeriod is the period that the usage page opens with.
const defaultUsagePeriod = "24h"

func (d dashboard) usagePage(w http.ResponseWriter, r *http.Request, current session) {
	chosen, usage, ok := d.loadUsage(w, r)
	if !ok {
		return
	}
	render(w, r, http.StatusOK, usageView(d.base, current.csrf, chosen, usage))
}

// usageLive patches the counts and budgets of the period.
func (d dashboard) usageLive(w http.ResponseWriter, r *http.Request, _ session) {
	chosen, usage, ok := d.loadUsage(w, r)
	if !ok {
		return
	}
	patchLive(w, r, usageContent(d.base, chosen, usage))
}

// loadUsage reads the usage of the period that the address asks for.
func (d dashboard) loadUsage(w http.ResponseWriter, r *http.Request) (period, admin.Usage, bool) {
	chosen, ok := findPeriod(r.URL.Query().Get("period"))
	if !ok {
		chosen, _ = findPeriod(defaultUsagePeriod)
	}
	usage, err := d.activity.Usage(r.Context(), time.Now().Add(-chosen.length))
	if err != nil {
		serverError(w, r, err)
		return chosen, usage, false
	}
	slices.SortStableFunc(usage.Budgets, func(first, second admin.AccountBudgetUsage) int {
		return compareAccounts(first.AccountSummary, second.AccountSummary)
	})
	return chosen, usage, true
}

type auditKind struct{ key, label string }

var auditKinds = []auditKind{
	{"", "All"},
	{"account", "Accounts"},
	{"credential", "Credentials"},
	{"user", "Users"},
}

func parseAuditFilter(values url.Values) storage.AuditFilter {
	filter := storage.AuditFilter{
		Actor:       values.Get("actor"),
		OlderThanID: pageCursor(values),
	}
	if kind := values.Get("kind"); slices.ContainsFunc(auditKinds, func(choice auditKind) bool { return choice.key == kind }) {
		filter.Kind = kind
	}
	return filter
}

func auditAddress(path string, filter storage.AuditFilter, before int64) string {
	values := url.Values{}
	if filter.Kind != "" {
		values.Set("kind", filter.Kind)
	}
	if filter.Actor != "" {
		values.Set("actor", filter.Actor)
	}
	if before > 0 {
		values.Set("before", strconv.FormatInt(before, 10))
	}
	return queryAddress(path, values)
}

type auditView struct {
	filter  storage.AuditFilter
	entries []storage.AuditEntry
	older   bool
	patched bool
	now     time.Time
}

func (d dashboard) auditPage(w http.ResponseWriter, r *http.Request, current session) {
	filter := parseAuditFilter(r.URL.Query())
	view, ok := d.loadAudit(w, r, filter)
	if !ok {
		return
	}
	view.patched = datastarRequest(r) && navigation(r) == ""
	switch {
	case !view.patched:
		render(w, r, http.StatusOK, auditPageView(d.base, current.csrf, view))
	case filter.OlderThanID > 0:
		appendRows(w, r, "#audit-rows", auditRows(d.base, view.entries, view.now), auditMore(d.base+"/audit", view))
	default:
		_ = datastar.NewSSE(w, r).PatchElementTempl(auditSection(d.base, view))
	}
}

// auditLive patches the newest actions of the filter.
func (d dashboard) auditLive(w http.ResponseWriter, r *http.Request, _ session) {
	filter := parseAuditFilter(r.URL.Query())
	filter.OlderThanID = 0
	view, ok := d.loadAudit(w, r, filter)
	if !ok {
		return
	}
	patchLive(w, r, auditResults(d.base, view))
}

// loadAudit reads the page of actions of filter. The view keeps the actor as
// typed; the query ignores the spaces around it.
func (d dashboard) loadAudit(w http.ResponseWriter, r *http.Request, filter storage.AuditFilter) (auditView, bool) {
	query := filter
	query.Actor = strings.TrimSpace(filter.Actor)
	entries, older, err := d.activity.Audit(r.Context(), query)
	if err != nil {
		serverError(w, r, err)
		return auditView{}, false
	}
	return auditView{filter: filter, entries: entries, older: older, now: time.Now()}, true
}

var auditActions = map[string]string{
	"account.add":               "Added account",
	"account.rename":            "Renamed account",
	"account.budget":            "Changed Olist budget",
	"account.credentials":       "Changed client credentials",
	"account.delete":            "Deleted account",
	"account.disable":           "Disabled account",
	"account.sync_retry":        "Requested sync retry",
	"account.enable":            "Enabled account",
	"account.authorize_start":   "Started authorization",
	"account.authorize":         "Authorized account",
	"account.authorize_failed":  "Authorization failed",
	"credential.create":         "Created credential",
	"credential.permissions":    "Changed access",
	"credential.account_remove": "Removed account access",
	"credential.rate":           "Changed rate limit",
	"credential.revoke":         "Revoked credential",
	"user.create":               "Created user",
	"user.reset_password":       "Reset password",
	"user.login":                "Signed in",
	"user.login_denied":         "Sign-in refused",
	"user.logout":               "Signed out",
}

// actionLabel names an audit action in words.
func actionLabel(action string) string {
	if label, ok := auditActions[action]; ok {
		return label
	}
	return action
}

func actorName(entry storage.AuditEntry) string {
	if entry.Actor == "" {
		return "no signed-in user"
	}
	return entry.Actor
}

// targetPath is the dashboard page of the target of an audit entry; empty when
// it has none.
func targetPath(entry storage.AuditEntry) string {
	switch entry.TargetKind {
	case "account":
		return "/accounts/" + entry.TargetRef
	case "credential":
		return "/credentials/" + entry.TargetRef
	}
	return ""
}

// operationTitle names the request of a log entry: the catalog summary, else
// the method and path.
func operationTitle(entry storage.AccessLogEntry) string {
	if op, ok := catalog.ByID(entry.OperationID); ok {
		return op.Summary
	}
	return entry.Method + " " + entry.Path
}

// credentialLabel names the caller of a request. A refused token shows its
// prefix.
func credentialLabel(entry storage.AccessLogEntry) string {
	switch {
	case entry.CredentialName != "":
		return entry.CredentialName
	case entry.TokenPrefix != "":
		return "No valid credential (" + entry.TokenPrefix + "…)"
	}
	return "No valid credential"
}

// accountList writes the accounts of a request.
func accountList(slugs string) string { return strings.ReplaceAll(slugs, ",", ", ") }

func statusClass(status int) string {
	switch {
	case status >= http.StatusInternalServerError:
		return "destructive"
	case status >= http.StatusBadRequest:
		return "warning"
	}
	return "success"
}

// duration writes how long a request took.
func duration(milliseconds float64) string {
	if milliseconds >= 1000 {
		return strconv.FormatFloat(milliseconds/1000, 'f', 1, 64) + " s"
	}
	return strconv.FormatFloat(milliseconds, 'f', 0, 64) + " ms"
}

func usageName(row storage.Usage) string {
	if row.ID == "" {
		return "No valid credential"
	}
	return row.Name
}

// usageQuery is the log filter of one row of the usage page.
func usageQuery(chosen period, row storage.Usage, byAccount bool) logQuery {
	query := logQuery{period: chosen.key}
	switch {
	case byAccount:
		query.account = row.ID
	case row.ID == "":
		query.credential = anonymous
	default:
		query.credential = row.ID
	}
	return query
}

func withStatus(query logQuery, status string) logQuery {
	query.status = status
	return query
}

type usageSection struct {
	title, column string
	rows          []storage.Usage
	byAccount     bool
}

func usageSections(usage admin.Usage) []usageSection {
	return []usageSection{
		{title: "By credential", column: "Credential", rows: usage.Credentials},
		{title: "By account", column: "Account", rows: usage.Accounts, byAccount: true},
	}
}
