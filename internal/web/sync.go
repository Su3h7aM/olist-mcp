package web

import (
	"errors"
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
	"github.com/Su3h7aM/olist-mcp/internal/web/components"
)

func (d dashboard) syncPage(w http.ResponseWriter, r *http.Request, current session) {
	list, now, ok := d.loadSync(w, r)
	if !ok {
		return
	}
	render(w, r, http.StatusOK, syncView(d.base, current.csrf, "Sync", list, now, nil))
}

// syncDetailPage is the sync of one account, in a dialog over the Sync list.
func (d dashboard) syncDetailPage(w http.ResponseWriter, r *http.Request, current session) {
	d.showSyncDetail(w, r, current, http.StatusOK, "")
}

func (d dashboard) retryUnavailableResource(w http.ResponseWriter, r *http.Request, current session) {
	slug := r.PathValue("slug")
	err := d.sync.RetryUnavailableResource(r.Context(), current.operator(r), slug, r.PostForm.Get("resource"))
	var invalid admin.FormError
	switch {
	case err == nil:
		d.setNotice(w, noticeSyncRetry, slug)
		goTo(w, r, d.base+"/sync/"+slug)
	case errors.Is(err, storage.ErrNotFound):
		d.notFound(w, r)
	case errors.As(err, &invalid):
		d.showSyncDetail(w, r, current, http.StatusBadRequest, invalid.Message)
	case errors.Is(err, storage.ErrSyncNotUnavailable):
		d.showSyncDetail(w, r, current, http.StatusConflict, "This resource cannot be retried now.")
	default:
		serverError(w, r, err)
	}
}

func (d dashboard) showSyncDetail(w http.ResponseWriter, r *http.Request, current session, status int, problem string) {
	list, now, ok := d.loadSync(w, r)
	if !ok {
		return
	}
	slug := r.PathValue("slug")
	at := findSync(list, slug)
	if at < 0 {
		d.notFound(w, r)
		return
	}
	account := list[at]
	note := d.takeNotice(w, r, accountNames([]storage.AccountSummary{account.Account}))
	view := rowDetail{
		title: account.Account.Name,
		url:   d.base + "/sync/" + slug,
		back:  d.base + "/sync",
		width: components.SyncDetailDialog,
		body:  syncDetail(d.base, current.csrf, account, now, note, problem),
	}
	d.showDetail(w, r, view, func(dialog templ.Component) {
		render(w, r, status, syncView(d.base, current.csrf, view.title, list, now, dialog))
	})
}

// syncLive patches the summary and the rows of the Sync list.
func (d dashboard) syncLive(w http.ResponseWriter, r *http.Request, _ session) {
	list, _, ok := d.loadSync(w, r)
	if !ok {
		return
	}
	patchLive(w, r, listDescription("sync-title", syncSummary(list)), syncRows(d.base, list))
}

// syncDetailLive patches the open dialog of one account. An account that is
// gone leaves the dialog as it is.
func (d dashboard) syncDetailLive(w http.ResponseWriter, r *http.Request, current session) {
	list, now, ok := d.loadSync(w, r)
	if !ok {
		return
	}
	at := findSync(list, r.PathValue("slug"))
	if at < 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	patchLive(w, r, syncDetailContent(d.base, current.csrf, list[at], now))
}

// findSync is the index of the account in list, or -1.
func findSync(list []admin.AccountSync, slug string) int {
	return slices.IndexFunc(list, func(account admin.AccountSync) bool { return account.Account.Slug == slug })
}

// loadSync reads the sync of every account, in the order of account lists.
func (d dashboard) loadSync(w http.ResponseWriter, r *http.Request) ([]admin.AccountSync, time.Time, bool) {
	now := time.Now()
	list, err := d.sync.Status(r.Context(), now)
	if err != nil {
		serverError(w, r, err)
		return nil, now, false
	}
	slices.SortStableFunc(list, func(a, b admin.AccountSync) int { return compareAccounts(a.Account, b.Account) })
	return list, now, true
}

func syncAccountName(account admin.AccountSync) string { return account.Account.Name }

func syncSummary(list []admin.AccountSync) string {
	if len(list) == 0 {
		return "No accounts yet. Add one to start the sync."
	}
	current, loading, attention := 0, 0, 0
	for _, account := range list {
		if account.NeedsAttention() {
			attention++
		}
		if account.Account.Status != accounts.StatusActive {
			continue
		}
		progress := initialSyncProgress(account)
		switch {
		case progress.total > 0 && progress.current == progress.total:
			current++
		case progress.loading:
			loading++
		}
	}
	alert := " need attention"
	if attention == 1 {
		alert = " needs attention"
	}
	return strconv.Itoa(current) + " up to date · " + strconv.Itoa(loading) + " loading · " + strconv.Itoa(attention) + alert
}

// syncProgress counts the resources that are up to date, the same ones that
// show the Current badge, so that the count and the badges agree. A resource
// that is behind is loaded but not up to date.
type syncProgress struct {
	current, total int64
	behind, failed int
	loading        bool
}

func initialSyncProgress(account admin.AccountSync) syncProgress {
	var progress syncProgress
	for _, resource := range account.Resources {
		if resource.Failure == admin.SyncUnavailable {
			continue
		}
		progress.total++
		switch resource.State {
		case admin.SyncCurrent:
			progress.current++
		case admin.SyncIncomplete:
			progress.loading = true
		case admin.SyncBehind:
			progress.behind++
		}
		if resource.Failure == admin.SyncFailed {
			progress.failed++
		}
	}
	return progress
}

func (p syncProgress) text() string {
	return grouped(p.current) + " of " + grouped(p.total) + " resources up to date"
}

func (p syncProgress) attention() string {
	var counts []string
	if p.behind > 0 {
		counts = append(counts, strconv.Itoa(p.behind)+" behind")
	}
	if p.failed > 0 {
		counts = append(counts, strconv.Itoa(p.failed)+" failed")
	}
	return strings.Join(counts, " · ")
}

// resourceLabel names a replica resource in words.
func resourceLabel(resource string) string {
	spec, _ := replica.ResourceByName(resource)
	return spec.Label
}

func syncRowStop(account admin.AccountSync) string {
	if needsNewCredentials(account.Account) {
		return "Olist rejected the client ID or secret"
	}
	title, _ := syncStop(account)
	return title
}

type accountLoad struct {
	resource string
	load     admin.Load
	others   int
}

// rowLoad picks the load that ends last by its estimate, so that the row
// answers when the account is ready; without estimates, the first one. ok is
// false when there is no load.
func rowLoad(account admin.AccountSync) (row accountLoad, ok bool) {
	for _, resource := range account.Resources {
		if resource.Load == nil {
			continue
		}
		if ok {
			row.others++
		}
		if !ok || (row.load.Of == 0 && resource.Load.Of > 0) || resource.Load.Left > row.load.Left {
			row.resource, row.load, ok = resourceLabel(resource.Resource), *resource.Load, true
		}
	}
	return row, ok
}

func (a accountLoad) text() string {
	text := a.resource + " · "
	if a.load.Of == 0 {
		text += "starting " + loadStage(a.load.Stage, false)
	} else {
		text += percent(a.load) + " of " + loadStage(a.load.Stage, false) + timeLeft(a.load.Left)
	}
	if a.others > 0 {
		text += " · " + strconv.Itoa(a.others) + " more loading"
	}
	return text
}

// loadStage names a stage of the initial load, at the start of a line or inside it.
func loadStage(stage admin.LoadStage, start bool) string {
	name := "details"
	if stage == admin.LoadList {
		name = "list"
	}
	if start {
		return strings.ToUpper(name[:1]) + name[1:]
	}
	return name
}

// loadText is the stage of a load with its numbers.
func loadText(load admin.Load) string {
	if load.Of == 0 {
		return loadStage(load.Stage, true) + ": starting"
	}
	return loadStage(load.Stage, true) + ": " + grouped(load.Done) + " of " + grouped(load.Of) + " (" + percent(load) + ")"
}

func percent(load admin.Load) string { return strconv.FormatInt(load.Done*100/load.Of, 10) + "%" }

// timeLeft is empty without an estimate: the page never guesses one.
func timeLeft(left time.Duration) string {
	if left <= 0 {
		return ""
	}
	if left < time.Minute {
		return " · under 1 min left"
	}
	return " · about " + span(left) + " left"
}

// recordsText counts the records of a resource, with the number that Olist
// reports when that says something more: during the detail stage, or when it
// differs from the replica. The list stage already shows it as its size. It is
// empty for a resource that has no data yet.
func recordsText(resource admin.ResourceSync) string {
	settled := resource.State == admin.SyncCurrent || resource.State == admin.SyncBehind
	if resource.Records == 0 && !settled {
		return ""
	}
	text := grouped(resource.Records) + " records"
	if resource.Records == 1 {
		text = "1 record"
	}
	listing := resource.Load != nil && resource.Load.Stage == admin.LoadList
	loading := resource.Load != nil && !listing
	if total := resource.OlistTotal; total != nil && !listing && (loading || *total != resource.Records) {
		text += " · Olist reports " + grouped(*total)
	}
	if resource.Backoff > 0 {
		text += " · " + grouped(resource.Backoff) + " waiting to retry"
	}
	return text
}

// jobText says which sync job of a resource failed, with the words that the job
// runner saved.
func jobText(job admin.JobFailure) string {
	text := loadStage(job.Stage, true) + " job"
	if job.Dead {
		text += " stopped"
	} else {
		text += " failed"
	}
	if job.Error != "" {
		text += ": " + job.Error
	}
	return text
}

// grouped writes a count with a comma between groups of three digits.
func grouped(n int64) string {
	text := strconv.FormatInt(n, 10)
	for at := len(text) - 3; at > 0 && text[at-1] != '-'; at -= 3 {
		text = text[:at] + "," + text[at:]
	}
	return text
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

func hasUnavailable(account admin.AccountSync) bool {
	return slices.ContainsFunc(account.Resources, unavailableResource)
}

func unavailableResource(resource admin.ResourceSync) bool {
	return resource.Failure == admin.SyncUnavailable || resource.DependencyUnavailable
}

func unavailableLabel(resource admin.ResourceSync) string {
	label := resourceLabel(resource.Resource)
	if resource.Failure != admin.SyncUnavailable {
		return label + " (related data)"
	}
	return label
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
	const clearsOnRecovery = "This message clears when the sync works again."
	switch {
	case failure == admin.SyncNoFailure || failure == admin.SyncUnavailable:
	case status != accounts.StatusActive:
		if failure != admin.SyncAuthorizationRequired {
			return clearsOnRecovery
		}
	case failure == admin.SyncAuthorizationRequired:
		return "Olist asked for a new authorization. The account is authorized now. " + clearsOnRecovery
	default:
		return "The sync retries by itself. " + clearsOnRecovery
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
