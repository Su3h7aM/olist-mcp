package web

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func (d dashboard) syncPage(w http.ResponseWriter, r *http.Request, current session) {
	now := time.Now()
	list, err := d.sync.Status(r.Context(), now)
	if err != nil {
		serverError(w)
		return
	}
	slices.SortStableFunc(list, func(a, b admin.AccountSync) int { return compareAccounts(a.Account, b.Account) })
	d.datastarPolicy(w)
	render(w, r, http.StatusOK, syncView(d.base, current.csrf, list, now))
}

func syncAccountName(account admin.AccountSync) string { return account.Account.Name }

// attentionSummary counts the accounts that give the operator a reason to act.
func attentionSummary(list []admin.AccountSync) string {
	count := 0
	for _, account := range list {
		if account.NeedsAttention() {
			count++
		}
	}
	switch count {
	case 0:
		return "No account needs attention."
	case 1:
		return "1 account needs attention."
	}
	return strconv.Itoa(count) + " accounts need attention."
}

var resourceLabels = map[string]string{replica.Orders.Name: "Orders"}

// resourceLabel names a replica resource in words.
func resourceLabel(resource string) string {
	if label, ok := resourceLabels[resource]; ok {
		return label
	}
	return resource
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
