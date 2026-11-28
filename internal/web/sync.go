package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func (d dashboard) syncPage(w http.ResponseWriter, r *http.Request, current session) {
	list, now, ok := d.loadSync(w, r)
	if !ok {
		return
	}
	d.datastarPolicy(w)
	render(w, r, http.StatusOK, syncView(d.base, current.csrf, "Sync", list, now, nil))
}

// syncDetailPage is the sync of one account, in a dialog over the Sync list.
func (d dashboard) syncDetailPage(w http.ResponseWriter, r *http.Request, current session) {
	list, now, ok := d.loadSync(w, r)
	if !ok {
		return
	}
	slug := r.PathValue("slug")
	at := slices.IndexFunc(list, func(account admin.AccountSync) bool { return account.Account.Slug == slug })
	if at < 0 {
		d.notFound(w, r)
		return
	}
	view := rowDetail{
		title: list[at].Account.Name,
		url:   d.base + "/sync/" + slug,
		back:  d.base + "/sync",
		body:  syncDetail(d.base, current.csrf, list[at], now),
	}
	d.showDetail(w, r, view, func(dialog templ.Component) {
		render(w, r, http.StatusOK, syncView(d.base, current.csrf, view.title, list, now, dialog))
	})
}

// loadSync reads the sync of every account, in the order of account lists.
func (d dashboard) loadSync(w http.ResponseWriter, r *http.Request) ([]admin.AccountSync, time.Time, bool) {
	now := time.Now()
	list, err := d.sync.Status(r.Context(), now)
	if err != nil {
		serverError(w)
		return nil, now, false
	}
	slices.SortStableFunc(list, func(a, b admin.AccountSync) int { return compareAccounts(a.Account, b.Account) })
	return list, now, true
}

func syncAccountName(account admin.AccountSync) string { return account.Account.Name }

// attentionSummary counts the accounts that give the operator a reason to act,
// and those that still load.
func attentionSummary(list []admin.AccountSync) string {
	attention, loading := 0, 0
	for _, account := range list {
		if account.NeedsAttention() {
			attention++
		}
		if account.Health() == admin.HealthLoading {
			loading++
		}
	}
	summary := strconv.Itoa(attention) + " accounts need attention."
	switch attention {
	case 0:
		summary = "No account needs attention."
	case 1:
		summary = "1 account needs attention."
	}
	switch loading {
	case 0:
		return summary
	case 1:
		return summary + " 1 account is loading."
	}
	return summary + " " + strconv.Itoa(loading) + " accounts are loading."
}

// resourceLabel names a replica resource in words.
func resourceLabel(resource string) string { return replica.SyncedResource(resource).Label }

// resourceList names the resources that match, in words.
func resourceList(account admin.AccountSync, match func(admin.ResourceSync) bool) string {
	var labels []string
	for _, resource := range account.Resources {
		if match(resource) {
			labels = append(labels, resourceLabel(resource.Resource))
		}
	}
	if len(labels) == len(account.Resources) {
		return "all resources"
	}
	return strings.Join(labels, ", ")
}

// syncHeadline is the one fact that the row of an account shows beside its
// status. It is empty when the status says it all.
func syncHeadline(account admin.AccountSync) string {
	if needsNewCredentials(account.Account) {
		return "Olist rejected the client ID or secret"
	}
	if title, _ := syncStop(account); title != "" {
		return title
	}
	switch account.Health() {
	case admin.HealthFailing:
		behind := func(r admin.ResourceSync) bool { return r.State == admin.SyncBehind }
		if slices.ContainsFunc(account.Resources, behind) {
			return "Behind: " + resourceList(account, behind)
		}
		return "Last attempt failed: " + resourceList(account, admin.ResourceSync.Failing)
	case admin.HealthLoading:
		loaded := 0
		for _, resource := range account.Resources {
			if resource.State == admin.SyncCurrent {
				loaded++
			}
		}
		return strconv.Itoa(loaded) + " of " + strconv.Itoa(len(account.Resources)) + " resources loaded"
	}
	return ""
}

// syncHealth is the label and the tone of the badge of an account that can
// sync. A blocked or disabled account shows its account status instead.
func syncHealth(health admin.SyncHealth) (label, tone string) {
	switch health {
	case admin.HealthFailing:
		return "Needs attention", "warning"
	case admin.HealthLoading:
		return "Loading", "info"
	case admin.HealthCurrent:
		return syncStateLabel(admin.SyncCurrent), syncStateTone(admin.SyncCurrent)
	}
	return syncStateLabel(admin.SyncNotStarted), syncStateTone(admin.SyncNotStarted)
}

// syncNotice explains failed attempts of one account once, for all the
// resources that have the same explanation.
type syncNotice struct {
	help      string
	resources []string
}

func syncNotices(account admin.AccountSync) []syncNotice {
	var notices []syncNotice
	for _, resource := range account.Resources {
		help := syncFailureHelp(resource.Failure, account.Account.Status)
		if help == "" {
			continue
		}
		at := slices.IndexFunc(notices, func(n syncNotice) bool { return n.help == help })
		if at < 0 {
			at = len(notices)
			notices = append(notices, syncNotice{help: help})
		}
		notices[at].resources = append(notices[at].resources, resourceLabel(resource.Resource))
	}
	return notices
}

func syncStateLabel(state admin.SyncState) string {
	switch state {
	case admin.SyncCurrent:
		return "Current"
	case admin.SyncBehind:
		return "Behind"
	case admin.SyncIncomplete:
		return "Incomplete"
	}
	return "Not started"
}

func syncStateTone(state admin.SyncState) string {
	switch state {
	case admin.SyncCurrent:
		return "success"
	case admin.SyncBehind, admin.SyncIncomplete:
		return "warning"
	}
	return "muted"
}

// syncFailureHelp says what a failed attempt means for an account. It is empty
// when there is nothing to add: no failure, or a missing authorization that the
// note of the account already explains.
func syncFailureHelp(failure admin.SyncFailure, status accounts.Status) string {
	switch {
	case failure == admin.SyncNoFailure:
	case status != accounts.StatusActive:
		if failure != admin.SyncAuthorizationRequired {
			return "This message clears after the next complete sync."
		}
	case failure == admin.SyncAuthorizationRequired:
		return "Olist asked for a new authorization. The account is authorized now, and this message clears after the next complete sync."
	default:
		return "The sync retries by itself. This message clears after the next complete sync."
	}
	return ""
}

// needsNewCredentials tells that an account cannot sync until the operator
// edits the client credentials that Olist rejected.
func needsNewCredentials(account storage.AccountSummary) bool {
	return account.Status != accounts.StatusActive && credentialsRejected(account)
}

// syncStop explains why the sync of an account does not run: a title and, when
// the title and the account status do not say it all, a text. Both are empty
// when the sync runs.
func syncStop(account admin.AccountSync) (title, text string) {
	status := account.Account.Status
	switch {
	case account.Paused:
		title = "Sync jobs paused"
	case status == accounts.StatusDisabled:
		title = "Sync stopped"
	case status != accounts.StatusActive:
		title = "Sync waits for authorization"
	default:
		return "", ""
	}
	switch {
	case status == accounts.StatusDisabled:
		text = "The account is disabled."
	case needsNewCredentials(account.Account):
		text = "Olist rejected the client ID or secret. Edit them, then authorize."
	case status == accounts.StatusReauthorizationRequired:
		text = "Olist no longer accepts the tokens."
	case status == accounts.StatusActive:
		text = "The account is authorized again. The jobs resume within a minute."
	}
	return title, text
}
