package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// defaultUsagePeriod is the period that the usage page opens with.
const defaultUsagePeriod = "24h"

func (d dashboard) usagePage(w http.ResponseWriter, r *http.Request, current session) {
	chosen, ok := findPeriod(r.URL.Query().Get("period"))
	if !ok {
		chosen, _ = findPeriod(defaultUsagePeriod)
	}
	usage, err := d.activity.Usage(r.Context(), time.Now().Add(-chosen.length))
	if err != nil {
		serverError(w)
		return
	}
	slices.SortStableFunc(usage.Budgets, func(first, second admin.AccountBudgetUsage) int {
		return compareAccounts(first.AccountSummary, second.AccountSummary)
	})
	d.datastarPolicy(w)
	render(w, r, http.StatusOK, usageView(d.base, current.csrf, chosen, usage))
}

func (d dashboard) auditPage(w http.ResponseWriter, r *http.Request, current session) {
	before, err := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	if err != nil || before < 0 {
		before = 0
	}
	entries, older, err := d.activity.Audit(r.Context(), before)
	if err != nil {
		serverError(w)
		return
	}
	d.datastarPolicy(w)
	now := time.Now()
	if datastarRequest(r) && before > 0 {
		appendRows(w, r, "#audit-rows", auditRows(d.base, entries, now), auditMore(d.base, entries, older))
		return
	}
	render(w, r, http.StatusOK, auditView(d.base, current.csrf, entries, before > 0, older, now))
}

var auditActions = map[string]string{
	"account.add":               "Added account",
	"account.rename":            "Renamed account",
	"account.budget":            "Changed Olist budget",
	"account.credentials":       "Changed client credentials",
	"account.delete":            "Deleted account",
	"account.disable":           "Disabled account",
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

// logTime is the UTC time of a log row: the clock time, with the date for
// another day. A live view makes relative times stale, so rows show the time.
func logTime(at, now time.Time) string {
	at, now = at.UTC(), now.UTC()
	if at.YearDay() == now.YearDay() && at.Year() == now.Year() {
		return at.Format("15:04:05")
	}
	return at.Format("02 Jan 15:04:05")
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
