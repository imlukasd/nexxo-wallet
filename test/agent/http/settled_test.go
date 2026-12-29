// nexxo-fp: b1c8e4c5
package agenthttp_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// running starts the payment of an intent and holds it at the wallet of its
// payer until release.
func (f *fixture) running(as *user, key string, lines ...line) (payment <-chan *reply, release func()) {
	f.t.Helper()
	other, err := pgx.Connect(f.t.Context(), socket+f.name)
	must(f.t, err)
	f.t.Cleanup(func() { other.Close(context.Background()) })
	hold, err := other.Begin(f.t.Context())
	must(f.t, err)
	_, err = hold.Exec(f.t.Context(), "SELECT FROM app.accounts WHERE id=$1 FOR UPDATE", as.id)
	must(f.t, err)
	payment = async(func() *reply { return f.pay(as, key, pin, lines...) })
	f.blocked(1, "the payment")
	return payment, func() { must(f.t, hold.Commit(f.t.Context())) }
}

// PREP-03: the page asks while a payment runs past the time of its intent.
func TestPREP03ExpiresDuringPayment(t *testing.T) {
	f, gia, secret := ready(t)
	id := f.prepare(secret, lunch...)
	key := *f.intent(gia, id).Key
	_, err := f.db.Exec(t.Context(), "UPDATE app.intents SET expires_at=clock_timestamp()+interval '1 second' WHERE id=$1", id)
	must(t, err)
	payment, release := f.running(gia, key, lunch...)
	_, err = f.db.Exec(t.Context(), "SELECT pg_sleep_until(expires_at) FROM app.intents WHERE id=$1", id)
	must(t, err)
	page := async(func() *reply { return f.wallet(gia, "GET", "intent?id="+id, nil) })
	f.blocked(2, "the page")
	release()
	(<-payment).want(201)
	var got intent
	(<-page).want(200).decode(&got)
	if got.State != "posted" || len(got.TransactionIDs) != 1 || got.Key != nil {
		t.Fatalf("expected the payment, got %+v", got)
	}
}

// PREP-03: a running payment is no way to find out about somebody else's intent.
func TestPREP03StrangerDoesNotWait(t *testing.T) {
	f, gia, secret := ready(t)
	id := f.prepare(secret, lunch...)
	payment, release := f.running(gia, *f.intent(gia, id).Key, lunch...)
	hoa := f.users["hoa"]
	f.wallet(hoa, "POST", "intents/dismiss", map[string]string{"id": id}).refused(404, "intent_not_found")
	f.wallet(hoa, "GET", "intent?id="+id, nil).refused(404, "intent_not_found")
	f.blocked(1, "still only the payment")
	release()
	(<-payment).want(201)
}

// PREP-03: the key of an intent belongs to its owner. For somebody else it is an
// ordinary key.
func TestPREP03SameKeyOtherUser(t *testing.T) {
	f, gia, secret := ready(t)
	hoa := f.users["hoa"]
	f.wallet(hoa, "POST", "pin", map[string]string{"password": password, "pin": pin}).want(204)
	id := f.prepare(secret, lunch...)
	key := *f.intent(gia, id).Key
	f.pay(hoa, key, pin, line{"khoa", "50000"}).want(201)
	if got := f.intent(gia, id); got.State != "awaiting" || got.Key == nil {
		t.Fatalf("expected a waiting intent, got %+v", got)
	}
	f.pay(gia, key, pin, lunch...).want(201)
	f.balances("gia 900000, hoa 1050000, khoa 1050000")
}

// PREP-03: only an own payment that was posted counts as "last paid". The list
// starts with the oldest, and entries follow the order of the lines.
func TestPREP03Details(t *testing.T) {
	f, gia, secret := ready(t)
	hoa := f.users["hoa"]
	f.wallet(hoa, "POST", "pin", map[string]string{"password": password, "pin": pin}).want(204)
	f.pay(hoa, "30000000-0000-4000-8000-000000000001", pin, line{"gia", "50000"}).want(201)
	f.pay(hoa, "30000000-0000-4000-8000-000000000002", pin, line{"khoa", "50000"}).want(201)
	f.pay(gia, "30000000-0000-4000-8000-000000000003", pin, line{"hoa", "1000000"}).want(201)
	f.pay(hoa, "30000000-0000-4000-8000-000000000004", pin, line{"gia", "1000000"}).want(201)
	f.pay(gia, "30000000-0000-4000-8000-000000000005", pin, line{"khoa", "1000000"}).want(201)
	f.pay(gia, "30000000-0000-4000-8000-000000000006", pin, line{"khoa", "1000000"}).want(422)
	_, err := f.db.Exec(t.Context(), "UPDATE app.decisions SET recorded_at=recorded_at-interval '1 day' WHERE k='30000000-0000-4000-8000-000000000005'")
	if err != nil {
		t.Logf("the ledger cannot be edited, as it should be: %v", err)
	}
	lines := []line{{"khoa", "20000"}, {"hoa", "30000"}}
	first, second := f.prepare(secret, lines...), f.prepare(secret, line{"hoa", "10000"})
	items := f.waiting(gia)
	if len(items) != 2 || items[0].ID != first || items[1].ID != second {
		t.Fatalf("expected %s before %s, got %+v", first, second, items)
	}
	var paidAt []string
	must(t, f.db.QueryRow(t.Context(), `SELECT ARRAY(SELECT max(d.recorded_at)::text FROM app.decisions d JOIN app.users u ON u.id=d.credit
        WHERE d.debit=$1 AND d.outcome='posted' AND d.kind='send' GROUP BY u.handle ORDER BY u.handle DESC)`, gia.id).Scan(&paidAt))
	for n := range lines {
		var same bool
		must(t, f.db.QueryRow(t.Context(), "SELECT $1::timestamptz=$2::timestamptz", paidAt[n], items[0].Lines[n].LastPaidAt).Scan(&same))
		if !same {
			t.Errorf("expected %s last paid at %s, got %v", lines[n].To, paidAt[n], items[0].Lines[n].LastPaidAt)
		}
	}
	f.pay(hoa, "30000000-0000-4000-8000-000000000007", pin, line{"gia", "100000"}).want(201)
	f.pay(gia, *items[0].Key, pin, lines...).want(201)
	var entries []string
	must(t, f.db.QueryRow(t.Context(), `SELECT ARRAY(SELECT id::text FROM app.decisions WHERE debit=$1 AND amount IN (20000,30000) ORDER BY amount)`, gia.id).Scan(&entries))
	if got := f.intent(gia, first).TransactionIDs; !slices.Equal(got, entries) {
		t.Fatalf("expected the entries %s, got %s", strings.Join(entries, " "), strings.Join(got, " "))
	}
}
