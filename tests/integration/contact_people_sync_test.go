//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// TestContactPeopleSync loads the contact typed fields and the people that the
// contact detail embeds, for two accounts with the same Olist ID, and proves the
// two-scan tombstone of the parent.
func TestContactPeopleSync(t *testing.T) {
	ctx := t.Context()
	pool := newOrderReplicaPool(t)
	queue := jobs.NewQueue(pool)
	kind := replicasync.JobKind(replica.Contacts)
	var mu sync.Mutex
	sweeps := map[string]int{}
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		params, _ := url.ParseQuery(req.RawQuery)
		switch {
		case req.Path == "/contatos":
			if params.Get("limit") != "100" || params.Get("offset") != "0" {
				return nil, errors.New("wrong contact page")
			}
			items := []string{contactListBody(account, 1)}
			if params.Get("dataAtualizacao") == "" {
				// A full sweep. The second contact disappears after the first.
				sweeps[account]++
				if sweeps[account] == 1 {
					items = append(items, contactListBody(account, 2))
				}
			}
			body := fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":%d}}`, strings.Join(items, ","), len(items))
			return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
		case strings.HasPrefix(req.Path, "/contatos/"):
			id, err := strconv.ParseInt(strings.TrimPrefix(req.Path, "/contatos/"), 10, 64)
			if err != nil || id < 1 || id > 2 {
				return nil, errors.New("unexpected contact detail")
			}
			if id == 2 && sweeps[account] > 1 {
				return &olist.Response{Status: http.StatusNotFound}, nil
			}
			return &olist.Response{Status: http.StatusOK, Body: []byte(contactDetailBody(account, id))}, nil
		}
		return nil, errors.New("unexpected sync path")
	})
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, handlers)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	finished := make(chan error, 1)
	go func() { finished <- runner.Run(runCtx) }()
	t.Cleanup(func() {
		stop()
		if err := <-finished; err != nil {
			t.Error(err)
		}
	})
	first, second := firstReplicaAccount, secondReplicaAccount
	for _, account := range []string{first, second} {
		if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: kind}); err != nil {
			t.Fatal(err)
		}
	}
	waitSync(t, pool, kind, first, time.Unix(0, 0))
	waitSync(t, pool, kind, second, time.Unix(0, 0))

	t.Run("typed contact detail", func(t *testing.T) {
		var got contactRow
		err := pool.QueryRow(ctx, `SELECT c.name,c.trade_name,c.code,c.status,c.person_type,c.crm_status,
 c.state_registration,c.city_registration,c.rg,c.mobile_phone,c.additional_phone,c.invoice_email,c.site,
 c.sex,c.profession,c.birthplace,c.notes,c.contact_notes,c.tax_regime::text,c.marital_status::text,
 c.credit_limit_amount::text,c.birth_date::text,c.created_at::text,c.address->>'municipio',c.billing_address->>'municipio',
 c.seller_id IS NOT NULL,c.price_list_id IS NOT NULL,s.name,p.olist_id
 FROM replica.contacts c JOIN replica.sellers s ON s.id=c.seller_id JOIN replica.price_lists p ON p.id=c.price_list_id
 WHERE c.account_id=$1 AND c.olist_id=1`, first).Scan(&got.Name, &got.TradeName, &got.Code, &got.Status,
			&got.PersonType, &got.CRMStatus, &got.StateRegistration, &got.CityRegistration, &got.RG, &got.MobilePhone,
			&got.AdditionalPhone, &got.InvoiceEmail, &got.Site, &got.Sex, &got.Profession, &got.Nationality, &got.Notes,
			&got.ContactNotes, &got.TaxRegime, &got.MaritalStatus, &got.CreditLimit, &got.BirthDate, &got.CreatedAt,
			&got.Address, &got.BillingAddress, &got.SellerSet, &got.PriceListSet, &got.SellerName, &got.PriceListOlistID)
		if err != nil {
			t.Fatal(err)
		}
		want := contactRow{
			Name: label1("Contact", first, 1), TradeName: label1("Trade", first, 1), Code: "C-1", Status: "A",
			PersonType: "J", CRMStatus: "P", StateRegistration: "IE-1", CityRegistration: "IM-1", RG: "RG-1",
			MobilePhone: "+5511999990001", AdditionalPhone: "+5511999990002", InvoiceEmail: "nfe@example.invalid",
			Site: "https://example.invalid", Sex: "masculino", Profession: "Engineer", Nationality: "Brasileira",
			Notes: "notes", ContactNotes: "contact notes", TaxRegime: "3", MaritalStatus: "2", CreditLimit: "1200.50",
			BirthDate: "1990-05-06", CreatedAt: "2026-01-01 10:00:00+00", Address: "Santos", BillingAddress: "Campinas",
			SellerSet: true, PriceListSet: true, SellerName: label1("Seller", first, 1), PriceListOlistID: 1,
		}
		if got != want {
			t.Fatalf("contact = %+v\nwant %+v", got, want)
		}
	})

	t.Run("people from the parent detail", func(t *testing.T) {
		for _, account := range []string{first, second} {
			names, err := contactPeopleNames(ctx, pool, account, 1)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{label1("Person", account, 11), label1("Person", account, 12)}
			if strings.Join(names, "|") != strings.Join(want, "|") {
				t.Fatalf("%s people = %v, want %v", account, names, want)
			}
		}
		var phone, extension, sector, email string
		err := pool.QueryRow(ctx, `SELECT p.phone,p.extension,p.sector,p.email FROM replica.contact_people p
 JOIN replica.contacts c ON c.id=p.contact_id WHERE c.account_id=$1 AND c.olist_id=1 AND p.ordinal=1`, first).
			Scan(&phone, &extension, &sector, &email)
		if err != nil || phone != "+5511999990012" || extension != "2" || sector != "Sales" || email != "person12@example.invalid" {
			t.Fatalf("second person = %q %q %q %q: %v", phone, extension, sector, email, err)
		}
	})

	t.Run("older detail cannot replace the people", func(t *testing.T) {
		var revision int64
		if err := pool.QueryRow(ctx, `SELECT revision FROM replica.contacts WHERE account_id=$1 AND olist_id=1`, first).Scan(&revision); err != nil {
			t.Fatal(err)
		}
		stale := strings.Replace(contactDetailBody(first, 1), label1("Person", first, 11), "stale person", 1)
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return replica.StoreContactDetail(ctx, tx, first, 1, revision-1, []byte(stale))
		}); err != nil {
			t.Fatal(err)
		}
		names, err := contactPeopleNames(ctx, pool, first, 1)
		if err != nil {
			t.Fatal(err)
		}
		if names[0] != label1("Person", first, 11) {
			t.Fatalf("people after an older detail = %v", names)
		}
	})

	t.Run("two sweeps tombstone the parent", func(t *testing.T) {
		latest := waitSync(t, pool, kind, first, time.Unix(0, 0))
		for scan := 1; scan <= 2; scan++ {
			latest = advanceSync(t, pool, kind, first, latest)
			var missed int
			var deleted bool
			if err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.contacts
 WHERE account_id=$1 AND olist_id=2`, first).Scan(&missed, &deleted); err != nil || missed != scan || deleted != (scan == 2) {
				t.Fatalf("scan %d: missed=%d deleted=%t: %v", scan, missed, deleted, err)
			}
		}
		var visible int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.contact_people p JOIN replica.contacts c ON c.id=p.contact_id
 WHERE c.account_id=$1 AND c.deleted_at IS NULL`, first).Scan(&visible); err != nil || visible != 2 {
			t.Fatalf("people of a live contact = %d: %v", visible, err)
		}
	})
}

// contactRow is the typed contact that the sync fills.
type contactRow struct {
	Name, TradeName, Code, Status, PersonType, CRMStatus string
	StateRegistration, CityRegistration, RG              string
	MobilePhone, AdditionalPhone, InvoiceEmail, Site     string
	Sex, Profession, Nationality, Notes, ContactNotes    string
	TaxRegime, MaritalStatus, CreditLimit, BirthDate     string
	CreatedAt, Address, BillingAddress                   string
	SellerSet, PriceListSet                              bool
	SellerName                                           string
	PriceListOlistID                                     int64
}

func contactPeopleNames(ctx context.Context, pool *pgxpool.Pool, account string, contact int64) ([]string, error) {
	rows, err := pool.Query(ctx, `SELECT p.name FROM replica.contact_people p JOIN replica.contacts c ON c.id=p.contact_id
 WHERE c.account_id=$1 AND c.olist_id=$2 ORDER BY p.ordinal`, account, contact)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func label1(kind, account string, id int64) string {
	return fmt.Sprintf("%s %d of %s", kind, id, account)
}

var contactStatus = func(id int64) string {
	if id == 2 {
		return "I"
	}
	return "A"
}

func contactListBody(account string, id int64) string {
	return fmt.Sprintf(`{"id":%d,"nome":%q,"codigo":"C-%d","fantasia":%q,"tipoPessoa":"J","situacao":%q,
 "telefone":"+5511999990001","email":"contact%d@example.invalid","dataAtualizacao":"2026-01-01T10:00:00Z"}`,
		id, label1("Contact", account, id), id, label1("Trade", account, id), contactStatus(id), id)
}

// contactDetailBody is the documented contact detail. The people field is
// nullable, so a detail without it leaves the stored people as they are.
func contactDetailBody(account string, id int64) string {
	people := fmt.Sprintf(`[{"id":11,"nome":%q,"telefone":"+5511999990011","ramal":"1","email":"person11@example.invalid","setor":"Sales"},
  {"id":12,"nome":%q,"telefone":"+5511999990012","ramal":"2","email":"person12@example.invalid","setor":"Sales"}]`,
		label1("Person", account, 11), label1("Person", account, 12))
	if id == 2 {
		people = fmt.Sprintf(`[{"id":21,"nome":%q,"email":"person21@example.invalid","setor":"Finance"}]`, label1("Person", account, 21))
	}
	return fmt.Sprintf(`{"id":%d,"nome":%q,"codigo":"C-%d","fantasia":%q,"tipoPessoa":"J","cpfCnpj":"00000000000",
 "inscricaoEstadual":"IE-1","inscricaoMunicipal":"IM-1","rg":"RG-1","telefone":"+5511999990001",
 "celular":"+5511999990001","telefoneAdicional":"+5511999990002","email":"contact%d@example.invalid",
 "emailNfe":"nfe@example.invalid","site":"https://example.invalid","situacao":%q,"statusCrm":"P",
  "endereco":{"municipio":"Santos","uf":"SP"},"enderecoCobranca":{"municipio":"Campinas","uf":"SP"},
 "regimeTributario":3,"estadoCivil":2,"profissao":"Engineer","sexo":"masculino","dataNascimento":"1990-05-06",
 "naturalidade":"Brasileira","nomePai":"Father","nomeMae":"Mother","cpfPai":"111","cpfMae":"222",
 "limiteCredito":1200.50,"observacoes":"notes","observacoesDoContato":"contact notes",
 "dataCriacao":"2026-01-01T10:00:00Z","dataAtualizacao":"2026-01-01T10:00:00Z",
 "vendedor":{"id":1,"nome":%q},"listaPreco":{"id":1},"tipos":[{"id":1,"descricao":"Cliente"}],"contatos":%s}`,
		id, label1("Contact", account, id), id, label1("Trade", account, id), id, contactStatus(id),
		label1("Seller", account, 1), people)
}

// waitSync waits for one completed sync cycle after the given time.
func waitSync(t *testing.T, pool *pgxpool.Pool, kind, account string, after time.Time) time.Time {
	t.Helper()
	deadline, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	for deadline.Err() == nil {
		var latest time.Time
		err := pool.QueryRow(deadline, `SELECT c.list_observed_at FROM replica_coverage c JOIN jobs j ON j.account_id=c.account_id
 WHERE c.account_id=$1 AND c.resource='contacts' AND c.initial_load_done AND c.last_error IS NULL
 AND c.list_observed_at > $2 AND j.kind=$3 AND j.next_run_at > statement_timestamp() + interval '1 minute'`,
			account, after, kind).Scan(&latest)
		if err == nil {
			waitDetailDrained(t, t.Context(), pool, account, replica.Contacts)
			return latest
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no completed sync for %s after %v", account, after)
	return time.Time{}
}

// advanceSync starts the next cycle now, as a full sweep.
func advanceSync(t *testing.T, pool *pgxpool.Pool, kind, account string, after time.Time) time.Time {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `UPDATE jobs SET next_run_at=statement_timestamp(), checkpoint=checkpoint - 'LastFull'
 WHERE kind=$1 AND account_id=$2`, kind, account); err != nil {
		t.Fatal(err)
	}
	return waitSync(t, pool, kind, account, after)
}
