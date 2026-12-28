// nexxo-fp: a5322d42
package agenthttp_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The wallet confirms what an assistant prepared, through the two routes that
// already move money. No tool prepares anything before MCP-008, so these tests
// call the function of the assistant with the digest of a real token.

const pin = "482915"

type line struct{ To, Amount string }

type intent struct {
	ID, State, PreparedBy, Total, CreatedAt, ExpiresAt string
	Key, Reason                                        *string
	TransactionIDs                                     []string
	Lines                                              []struct {
		To, Amount string
		LastPaidAt *string
	}
}

func digestOf(t *testing.T, secret string) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(secret, "nxw_"))
	must(t, err)
	digest := sha256.Sum256(raw)
	return digest[:]
}

// prepare returns the ID that an assistant would put into its link.
func (f *fixture) prepare(secret string, lines ...line) (id string) {
	f.t.Helper()
	var targets, amounts []string
	for _, l := range lines {
		targets, amounts = append(targets, l.To), append(amounts, l.Amount)
	}
	var outcome string
	must(f.t, f.db.QueryRow(f.t.Context(), "SELECT outcome,COALESCE(intent_id::text,'') FROM app.agent_prepare($1,$2,$3::text[]::bigint[])",
		digestOf(f.t, secret), targets, amounts).Scan(&outcome, &id))
	if outcome != "created" {
		f.t.Fatalf("expected a new intent, got %s", outcome)
	}
	return id
}

// ready starts the wallet, gives gia a PIN and connects an assistant.
func ready(t *testing.T) (f *fixture, gia *user, secret string) {
	t.Helper()
	f = setup(t, agentPassword, "gia", "hoa", "khoa")
	gia = f.users["gia"]
	f.wallet(gia, "POST", "pin", map[string]string{"password": password, "pin": pin}).want(204)
	return f, gia, f.connect("gia").Token
}

func (f *fixture) intent(as *user, id string) (got intent) {
	f.t.Helper()
	f.wallet(as, "GET", "intent?id="+id, nil).want(200).decode(&got)
	return got
}

func (f *fixture) waiting(as *user) []intent {
	f.t.Helper()
	var got struct{ Items []intent }
	r := f.wallet(as, "GET", "intents", nil).want(200)
	r.decode(&got)
	if got.Items == nil {
		f.t.Fatalf("expected a list, got %s", r.body)
	}
	return got.Items
}

// pay confirms through /v1/transfers for one person and /v1/batches for more.
func (f *fixture) pay(as *user, key, digits string, lines ...line) *reply {
	f.t.Helper()
	path, body := "transfers", map[string]any{"pin": digits}
	if len(lines) == 1 {
		body["to"], body["amount"] = lines[0].To, lines[0].Amount
	} else {
		path = "batches"
		items := []map[string]string{}
		for _, l := range lines {
			items = append(items, map[string]string{"to": l.To, "amount": l.Amount})
		}
		body["lines"] = items
	}
	if digits == "" {
		delete(body, "pin")
	}
	data, err := json.Marshal(body)
	must(f.t, err)
	return f.do("pay through "+path, "POST", origin+"/v1/"+path, data, map[string]string{
		"Origin": origin, "X-Wallet-Request": "1", "Content-Type": "application/json", "X-Actor-ID": as.id, "Idempotency-Key": key,
	}, as.cookie)
}

func (f *fixture) balances(want string) {
	f.t.Helper()
	var got string
	must(f.t, f.db.QueryRow(f.t.Context(), `SELECT string_agg(u.handle||' '||w.balance,', ' ORDER BY u.handle)
        FROM app.wallets w JOIN app.users u ON u.id=w.id`).Scan(&got))
	if got != want {
		f.t.Fatalf("expected the balances %s, got %s", want, got)
	}
}

const untouched = "gia 1000000, hoa 1000000, khoa 1000000"

var (
	lunch  = []line{{"hoa", "100000"}}
	dinner = []line{{"hoa", "250000"}, {"khoa", "120000"}}
)

// PREP-03: one person goes through /v1/transfers, several through /v1/batches.
func TestPREP03Confirm(t *testing.T) {
	for _, tc := range []struct {
		name            string
		lines           []line
		total, balances string
	}{
		{"one_person", lunch, "100000", "gia 900000, hoa 1100000, khoa 1000000"},
		{"two_people", dinner, "370000", "gia 630000, hoa 1250000, khoa 1120000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, gia, secret := ready(t)
			if items := f.waiting(gia); len(items) != 0 {
				t.Fatalf("expected nothing waiting, got %v", items)
			}
			id := f.prepare(secret, tc.lines...)
			items := f.waiting(gia)
			if len(items) != 1 || items[0].ID != id {
				t.Fatalf("expected the intent %s, got %+v", id, items)
			}
			got := f.intent(gia, id)
			for _, i := range []intent{items[0], got} {
				if i.State != "awaiting" || i.PreparedBy != "Claude" || i.Total != tc.total || i.Reason != nil || i.Key == nil ||
					i.TransactionIDs == nil || len(i.TransactionIDs) != 0 || len(i.Lines) != len(tc.lines) {
					t.Fatalf("unexpected intent %+v", i)
				}
				for n, l := range i.Lines {
					if (line{l.To, l.Amount}) != tc.lines[n] || l.LastPaidAt != nil {
						t.Fatalf("line %d: expected %v and never paid before, got %+v", n, tc.lines[n], l)
					}
				}
				from, err := time.Parse(time.RFC3339, i.CreatedAt)
				must(t, err)
				to, err := time.Parse(time.RFC3339, i.ExpiresAt)
				must(t, err)
				if to.Sub(from) != 30*time.Minute {
					t.Fatalf("expected 30 minutes, got %s", to.Sub(from))
				}
			}

			// A wrong or missing PIN leaves it open.
			f.pay(gia, *got.Key, "111222", tc.lines...).refused(403, "pin_incorrect")
			f.pay(gia, *got.Key, "", tc.lines...).refused(403, "pin_required")
			f.balances(untouched)
			first := f.pay(gia, *got.Key, pin, tc.lines...).want(201)
			f.balances(tc.balances)

			after := f.intent(gia, id)
			if after.State != "posted" || after.Key != nil || len(after.TransactionIDs) != len(tc.lines) {
				t.Fatalf("expected a posted intent without its key, got %+v", after)
			}
			for _, paid := range after.TransactionIDs {
				if !strings.Contains(string(first.body), paid) {
					t.Fatalf("the receipt %s does not name %s", first.body, paid)
				}
			}
			for _, l := range after.Lines {
				if l.LastPaidAt == nil {
					t.Fatalf("%s was paid just now", l.To)
				}
			}
			if items := f.waiting(gia); len(items) != 0 {
				t.Fatalf("expected nothing waiting, got %+v", items)
			}
			// The same key again, without a PIN and after its time: same receipt.
			f.exec("UPDATE app.intents SET created_at=created_at-interval '1 hour', expires_at=expires_at-interval '1 hour'")
			if again := f.pay(gia, *got.Key, "", tc.lines...).want(201); string(again.body) != string(first.body) {
				t.Fatalf("expected %s again, got %s", first.body, again.body)
			}
			f.balances(tc.balances)
			// The next intent for the same people shows that they were paid before.
			next := f.intent(gia, f.prepare(secret, tc.lines...))
			if next.Lines[0].LastPaidAt == nil {
				t.Fatal("no hint of the recent payment")
			}
		})
	}
}

// PREP-03: other content under the key of an intent moves nothing, on either route.
func TestPREP03Content(t *testing.T) {
	f, gia, secret := ready(t)
	one := f.intent(gia, f.prepare(secret, lunch...))
	two := f.intent(gia, f.prepare(secret, dinner...))
	for label, r := range map[string]*reply{
		"another amount":         f.pay(gia, *one.Key, pin, line{"hoa", "900000"}),
		"another person":         f.pay(gia, *one.Key, pin, line{"khoa", "100000"}),
		"the other route":        f.pay(gia, *one.Key, pin, dinner...),
		"one line of two":        f.pay(gia, *two.Key, pin, dinner[0]),
		"another amount in list": f.pay(gia, *two.Key, pin, line{"hoa", "250000"}, line{"khoa", "120001"}),
	} {
		r.label = label
		r.refused(409, "key_reused")
	}
	f.balances(untouched)
	f.expect("no decision", "SELECT count(*)=0 FROM app.decisions WHERE kind='send'")
	f.pay(gia, *one.Key, pin, lunch...).want(201)
	f.pay(gia, *two.Key, pin, dinner...).want(201)
	f.balances("gia 530000, hoa 1350000, khoa 1120000")
}

// PREP-03: a dismissed or expired intent is closed for good, and the log says why.
func TestPREP03Closed(t *testing.T) {
	f, gia, secret := ready(t)
	declined, late := f.prepare(secret, lunch...), f.prepare(secret, dinner...)
	keys := map[string]string{declined: *f.intent(gia, declined).Key, late: *f.intent(gia, late).Key}
	decline := func(as *user, id string) *reply {
		return f.wallet(as, "POST", "intents/dismiss", map[string]string{"id": id})
	}
	state := func(r *reply, want string) {
		t.Helper()
		if got := strings.TrimSpace(string(r.want(200).body)); got != `{"state":"`+want+`"}` {
			t.Fatalf("expected the state %s, got %s", want, got)
		}
	}
	state(decline(gia, declined), "dismissed")
	state(decline(gia, declined), "dismissed")
	f.exec("UPDATE app.intents SET created_at=created_at-interval '1 hour', expires_at=expires_at-interval '1 hour' WHERE id=$1", late)
	state(decline(gia, late), "expired")
	for id, lines := range map[string][]line{declined: lunch, late: dinner} {
		r := f.pay(gia, keys[id], pin, lines...)
		r.refused(403, "intent_closed")
		route := map[int]string{1: "/v1/transfers", 2: "/v1/batches"}[len(lines)]
		f.logged(map[string]any{"route": route, "outcome": "intent_closed", "status": 403, "request_id": r.header.Get("X-Request-ID")})
	}
	if got := f.intent(gia, declined); got.State != "dismissed" || got.Key != nil {
		t.Fatalf("expected a dismissed intent without its key, got %+v", got)
	}
	if got := f.intent(gia, late); got.State != "expired" || got.Key != nil {
		t.Fatalf("expected an expired intent without its key, got %+v", got)
	}
	f.balances(untouched)

	// Paid first, declined afterwards: the money has moved, and that is the answer.
	paid := f.prepare(secret, line{"hoa", "1"})
	f.pay(gia, *f.intent(gia, paid).Key, pin, line{"hoa", "1"}).want(201)
	state(decline(gia, paid), "posted")
}

// PREP-03: an intent shows nothing to anybody else.
func TestPREP03OtherUser(t *testing.T) {
	f, gia, secret := ready(t)
	hoa := f.users["hoa"]
	id := f.prepare(secret, lunch...)
	const unknown = "30000000-0000-4000-8000-000000000001"
	for _, who := range []struct {
		as *user
		id string
	}{{hoa, id}, {gia, unknown}} {
		f.wallet(who.as, "GET", "intent?id="+who.id, nil).refused(404, "intent_not_found")
		f.wallet(who.as, "POST", "intents/dismiss", map[string]string{"id": who.id}).refused(404, "intent_not_found")
	}
	if items := f.waiting(hoa); len(items) != 0 {
		t.Fatalf("hoa sees %+v", items)
	}
	for _, query := range []string{"intent", "intent?id=", "intent?id=1", "intent?id=" + strings.ToUpper(id), "intent?id=" + id + "&id=" + id} {
		f.wallet(gia, "GET", query, nil).refused(400, "invalid_request")
	}
	for _, body := range []any{map[string]string{}, map[string]string{"id": "1"}, map[string]string{"id": id, "pin": pin}} {
		f.wallet(gia, "POST", "intents/dismiss", body).refused(400, "invalid_request")
	}
	for _, path := range []string{"intents", "intent?id=" + id} {
		f.wallet(nil, "GET", path, nil).refused(401, "unauthorized")
	}
	// The token of the assistant opens none of these doors.
	header := map[string]string{"Authorization": "Bearer " + secret, "X-Actor-ID": gia.id}
	f.do("intents with a token", "GET", origin+"/v1/intents", nil, header, nil).refused(401, "unauthorized")
	if got := f.intent(gia, id); got.State != "awaiting" {
		t.Fatalf("expected the intent to be open, got %s", got.State)
	}
}

// async sends one request while the test watches the database.
func async(send func() *reply) <-chan *reply {
	done := make(chan *reply, 1)
	go func() {
		defer close(done)
		done <- send()
	}()
	return done
}

func (f *fixture) blocked(want int, label string) {
	f.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		var got int
		must(f.t, f.db.QueryRow(f.t.Context(), `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database()
            AND usename='wallet_app' AND cardinality(pg_blocking_pids(pid))>0`).Scan(&got))
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("%s: expected %d waiting requests, got %d", label, want, got)
		}
	}
}

// PREP-03: the payment waits for money while the user declines in another tab.
// Declining has to wait for it. A claim that was committed on its own would let
// the intent be called dismissed and be paid a moment later.
func TestPREP03DismissDuringPayment(t *testing.T) {
	f, gia, secret := ready(t)
	id := f.prepare(secret, lunch...)
	key := *f.intent(gia, id).Key
	// A connection of its own: inside a transaction f.db would not see new sessions.
	other, err := pgx.Connect(t.Context(), socket+f.name)
	must(t, err)
	defer other.Close(context.Background())
	hold, err := other.Begin(t.Context())
	must(t, err)
	_, err = hold.Exec(t.Context(), "SELECT FROM app.accounts WHERE id=$1 FOR UPDATE", gia.id)
	must(t, err)
	payment := async(func() *reply { return f.pay(gia, key, pin, lunch...) })
	f.blocked(1, "the payment")
	declined := async(func() *reply { return f.wallet(gia, "POST", "intents/dismiss", map[string]string{"id": id}) })
	f.blocked(2, "declining")
	must(t, hold.Commit(t.Context()))
	(<-payment).want(201)
	if got := strings.TrimSpace(string((<-declined).want(200).body)); got != `{"state":"posted"}` {
		t.Fatalf("expected posted, got %s", got)
	}
	f.balances("gia 900000, hoa 1100000, khoa 1000000")
}

// PREP-03: two tabs confirm at the same time.
func TestPREP03TwoTabs(t *testing.T) {
	for name, lines := range map[string][]line{"one_person": lunch, "two_people": dinner} {
		t.Run(name, func(t *testing.T) {
			f, gia, secret := ready(t)
			key := *f.intent(gia, f.prepare(secret, lines...)).Key
			pay := func() *reply { return f.pay(gia, key, pin, lines...) }
			first, second := async(pay), async(pay)
			a, b := (<-first).want(201), (<-second).want(201)
			if string(a.body) != string(b.body) {
				t.Fatalf("two receipts for one intent: %s and %s", a.body, b.body)
			}
			f.expect("paid once", "SELECT count(*)=$1 FROM app.decisions WHERE kind='send'", len(lines))
		})
	}
}

// PREP-03: a refusal by the ledger is final and has a reason.
func TestPREP03NotEnough(t *testing.T) {
	f, gia, secret := ready(t)
	single := f.intent(gia, f.prepare(secret, line{"hoa", "900000"}))
	list := f.intent(gia, f.prepare(secret, line{"hoa", "900000"}, line{"khoa", "1"}))
	f.pay(gia, "30000000-0000-4000-8000-000000000001", pin, line{"khoa", "500000"}).want(201)
	f.pay(gia, *single.Key, pin, line{"hoa", "900000"}).want(422)
	f.pay(gia, *list.Key, pin, line{"hoa", "900000"}, line{"khoa", "1"}).want(422)
	for _, id := range []string{single.ID, list.ID} {
		if got := f.intent(gia, id); got.State != "refused" || got.Reason == nil || *got.Reason != "insufficient_funds" || got.Key != nil {
			t.Fatalf("expected a refusal for lack of money, got %+v", got)
		}
	}
	f.balances("gia 500000, hoa 1000000, khoa 1500000")
}

// PREP-03: while writes are stopped nothing is paid or lost. Declining still works.
func TestPREP03WriteStop(t *testing.T) {
	f, gia, secret := ready(t)
	id, other := f.prepare(secret, lunch...), f.prepare(secret, dinner...)
	key := *f.intent(gia, id).Key
	f.exec("SELECT app.stop_writes('integrity')")
	f.pay(gia, key, pin, lunch...).refused(503, "unavailable")
	f.balances(untouched)
	if got := f.intent(gia, id); got.State != "awaiting" {
		t.Fatalf("expected the intent to stay open, got %s", got.State)
	}
	f.wallet(gia, "POST", "intents/dismiss", map[string]string{"id": other}).want(200)
	if items := f.waiting(gia); len(items) != 1 || items[0].ID != id {
		t.Fatalf("expected one waiting intent, got %+v", items)
	}
}

// PREP-03: every failure is logged with its request, and no line tells what was
// prepared.
func TestPREP03Logs(t *testing.T) {
	f, gia, secret := ready(t)
	id := f.prepare(secret, dinner...)
	key := *f.intent(gia, id).Key
	f.pay(gia, key, pin, line{"hoa", "250000"}, line{"khoa", "999"}).want(409)
	hold, err := f.db.Begin(t.Context())
	must(t, err)
	_, err = hold.Exec(t.Context(), "LOCK TABLE app.intents IN ACCESS EXCLUSIVE MODE")
	must(t, err)
	replies := map[string]<-chan *reply{
		"/v1/intents":         async(func() *reply { return f.wallet(gia, "GET", "intents", nil) }),
		"/v1/intent":          async(func() *reply { return f.wallet(gia, "GET", "intent?id="+id, nil) }),
		"/v1/intents/dismiss": async(func() *reply { return f.wallet(gia, "POST", "intents/dismiss", map[string]string{"id": id}) }),
	}
	failed := map[string]*reply{}
	for route, done := range replies {
		failed[route] = <-done
	}
	must(t, hold.Rollback(t.Context()))
	for route, r := range failed {
		r.refused(503, "unavailable")
		f.logged(map[string]any{"route": route, "status": 503, "request_id": r.header.Get("X-Request-ID")})
	}
	f.pay(gia, key, pin, dinner...).want(201)
	log := regexp.MustCompile(`"(time|request_id)":"[^"]*"`).ReplaceAllString(f.log.String(), "")
	for _, private := range []string{key, id, gia.id, "khoa", "250000", "120000", "370000", "Claude", pin, secret} {
		if strings.Contains(log, private) {
			t.Errorf("the log contains %q", private)
		}
	}
}

// PREP-03: the assistant itself has no new tool yet, and the old ones still work.
func TestPREP03NoToolYet(t *testing.T) {
	f, _, secret := ready(t)
	f.prepare(secret, lunch...)
	var got struct{ Tools []struct{ Name string } }
	f.result(f.mcp(secret, "tools/list", map[string]any{}), &got)
	var names []string
	for _, tool := range got.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if want := []string{"get_balance", "list_transactions", "summarize_transactions"}; !slices.Equal(names, want) {
		t.Fatalf("expected the tools %v, got %v", want, names)
	}
	if got := f.answer(secret, "get_balance", nil)["balance"]; got != "1000000" {
		t.Fatalf("expected 1000000, got %v", got)
	}
}
