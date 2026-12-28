// nexxo-fp: c9b0a6c8
package agent_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// An assistant prepares an intent and only the wallet can confirm it. These
// tests call the ledger as the wallet does, one attempt per confirmation.

type line struct {
	to     string
	amount int64
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

type prepared struct {
	outcome string
	id      string // empty when nothing is open under this answer
	target  string // the line that cannot be paid
}

func split(lines []line) (targets []string, amounts []int64) {
	targets, amounts = []string{}, []int64{}
	for _, l := range lines {
		targets, amounts = append(targets, l.to), append(amounts, l.amount)
	}
	return targets, amounts
}

func prepare(ctx context.Context, q querier, digest []byte, lines ...line) (p prepared, err error) {
	targets, amounts := split(lines)
	err = q.QueryRow(ctx, `SELECT outcome,COALESCE(intent_id::text,''),COALESCE(target,'')
        FROM app.agent_prepare($1,$2,$3)`, digest, targets, amounts).Scan(&p.outcome, &p.id, &p.target)
	return p, err
}

// open prepares a new intent and returns its ID and its key, which only the
// superuser of the test can look up.
func (f *fixture) open(digest []byte, lines ...line) (id, key string) {
	f.t.Helper()
	p, err := prepare(f.t.Context(), f.db, digest, lines...)
	if err != nil || p.outcome != "created" {
		f.t.Fatalf("expected a new intent for %v, got %+v, %v", lines, p, err)
	}
	must(f.t, f.db.QueryRow(f.t.Context(), "SELECT k::text FROM app.intents WHERE id=$1", p.id).Scan(&key))
	return p.id, key
}

func claim(ctx context.Context, q querier, owner, key string, lines ...line) error {
	targets, amounts := split(lines)
	_, err := q.Exec(ctx, "SELECT app.claim_intent($1,$2,$3,$4)", owner, key, targets, amounts)
	return err
}

// send is the last step of a confirmation, through the function that the number
// of lines asks for.
func send(ctx context.Context, q querier, owner, key string, lines ...line) (outcome, id string, err error) {
	if len(lines) == 1 {
		err = q.QueryRow(ctx, "SELECT outcome,COALESCE(decision_id::text,'') FROM app.send($1,$2,$3,$4,1)",
			owner, key, lines[0].to, lines[0].amount).Scan(&outcome, &id)
		return outcome, id, err
	}
	targets, amounts := split(lines)
	err = q.QueryRow(ctx, "SELECT outcome,COALESCE(batch_id::text,'') FROM app.send_batch($1,$2,$3,$4,1)",
		owner, key, targets, amounts).Scan(&outcome, &id)
	return outcome, id, err
}

// confirm claims and sends in one transaction, as the wallet does.
func (f *fixture) confirm(owner, key, want string, lines ...line) (id string) {
	f.t.Helper()
	tx, err := f.as("wallet_app").Begin(f.t.Context())
	must(f.t, err)
	must(f.t, claim(f.t.Context(), tx, owner, key, lines...))
	outcome, id, err := send(f.t.Context(), tx, owner, key, lines...)
	if err != nil || outcome != want {
		f.t.Fatalf("confirming %v: expected %s, got %q, %v", lines, want, outcome, err)
	}
	must(f.t, tx.Commit(f.t.Context()))
	return id
}

func dismiss(ctx context.Context, q querier, owner, id string) (state string, err error) {
	err = q.QueryRow(ctx, "SELECT COALESCE(app.dismiss_intent($1,$2),'')", owner, id).Scan(&state)
	return state, err
}

// state is what the assistant learns: state, reason and transaction IDs.
func (f *fixture) state(digest []byte, id string) string {
	f.t.Helper()
	var state, reason string
	var paid []string
	err := f.as("wallet_agent").QueryRow(f.t.Context(), `SELECT state,COALESCE(reason,''),transaction_ids::text[]
        FROM app.agent_intent($1,$2)`, digest, id).Scan(&state, &reason, &paid)
	if err == pgx.ErrNoRows {
		return "none"
	}
	must(f.t, err)
	return strings.TrimSpace(fmt.Sprintf("%s %s %d", state, reason, len(paid)))
}

func (f *fixture) wantState(digest []byte, id, want string) {
	f.t.Helper()
	if got := f.state(digest, id); got != want {
		f.t.Fatalf("expected the state %q, got %q", want, got)
	}
}

func (f *fixture) balances(want string) {
	f.t.Helper()
	var got string
	must(f.t, f.db.QueryRow(f.t.Context(), "SELECT string_agg(balance::text,' ' ORDER BY id) FROM app.wallets").Scan(&got))
	if got != want {
		f.t.Fatalf("expected the balances %s, got %s", want, got)
	}
}

func (f *fixture) sends(want int) {
	f.t.Helper()
	f.expect(fmt.Sprintf("%d stored payments", want), "SELECT count(*)=$1 FROM app.decisions WHERE kind='send'", want)
}

// pins lets everybody pay with version 1, as if the wallet had compared it.
func (f *fixture) pins() {
	f.exec("INSERT INTO app.transfer_pins(user_id,pin_phc,version,tries) SELECT id,'unused',1,0 FROM app.users")
}

func (f *fixture) expire(id string) {
	f.exec("UPDATE app.intents SET created_at=clock_timestamp()-interval '31 minutes', expires_at=clock_timestamp()-interval '1 minute' WHERE id=$1", id)
}

// background runs one call that is expected to wait for a lock.
func (f *fixture) background(c *pgx.Conn, run func(context.Context) (string, error)) (waits func(string), result func() (string, error)) {
	f.t.Helper()
	type answer struct {
		value string
		err   error
	}
	done := make(chan answer, 1)
	ctx := f.t.Context()
	pid := int(c.PgConn().PID())
	go func() {
		value, err := run(ctx)
		done <- answer{value, err}
	}()
	waits = func(label string) {
		f.t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			var waiting bool
			must(f.t, f.db.QueryRow(ctx, "SELECT cardinality(pg_blocking_pids($1))>0", pid).Scan(&waiting))
			if waiting {
				return
			}
			if len(done) > 0 || time.Now().After(deadline) {
				f.t.Fatalf("%s did not wait", label)
			}
		}
	}
	return waits, func() (string, error) { a := <-done; return a.value, a.err }
}

var (
	lunch  = []line{{"hoa", 100000}}
	dinner = []line{{"hoa", 250000}, {"khoa", 120000}}
)

// PREP-01: an intent is stored exactly as asked, moves nothing and never tells
// its key.
func TestPREP01Prepare(t *testing.T) {
	f := setup(t)
	digest, _ := f.connect(gia)
	agent := f.as("wallet_agent")
	first, err := prepare(t.Context(), agent, digest, dinner...)
	must(t, err)
	if first.outcome != "created" || first.id == "" || first.target != "" {
		t.Fatalf("expected a new intent, got %+v", first)
	}
	f.expect("owner, total, name and 30 minutes", `SELECT owner=$2 AND total=370000 AND prepared_by='Claude' AND dismissed_at IS NULL
        AND expires_at-created_at=interval '30 minutes' AND created_at > clock_timestamp()-interval '10 seconds'
        AND uuid_extract_version(k)=4 AND k<>id FROM app.intents WHERE id=$1`, first.id, gia)
	f.expect("the lines in their order", `SELECT string_agg(target||' '||amount,',' ORDER BY line)='hoa 250000,khoa 120000'
        AND min(line)=1 FROM app.intent_lines WHERE intent_id=$1`, first.id)

	// A repeated call after a timeout finds the same intent.
	again, err := prepare(t.Context(), agent, digest, dinner...)
	must(t, err)
	if again.outcome != "open" || again.id != first.id {
		t.Fatalf("expected the open intent %s, got %+v", first.id, again)
	}
	for _, other := range [][]line{{dinner[1], dinner[0]}, {dinner[0]}, {{"hoa", 250001}, {"khoa", 120000}}} {
		if p, err := prepare(t.Context(), agent, digest, other...); err != nil || p.outcome != "created" || p.id == first.id {
			t.Fatalf("expected another intent for %v, got %+v, %v", other, p, err)
		}
	}
	var key, answers string
	must(t, f.db.QueryRow(t.Context(), "SELECT k::text FROM app.intents WHERE id=$1", first.id).Scan(&key))
	must(t, agent.QueryRow(t.Context(), `SELECT (SELECT row_to_json(p)::text FROM app.agent_prepare($1,$2,$3) p)
        || (SELECT row_to_json(i)::text FROM app.agent_intent($1,$4) i)`, digest, []string{"hoa", "khoa"}, []int64{250000, 120000}, first.id).Scan(&answers))
	if strings.Contains(answers, key) {
		t.Fatal("the assistant was told the key of an intent")
	}
	f.sends(0)
	f.balances("1000000 1000000 1000000")
}

// PREP-01: what can never be paid is refused before it is stored. A name that is
// free today could belong to anybody by the time of the confirmation.
func TestPREP01Refusals(t *testing.T) {
	f := setup(t)
	digest, _ := f.connect(gia)
	agent := f.as("wallet_agent")
	for _, tc := range []struct {
		lines []line
		want  prepared
	}{
		{[]line{{"nobody_yet", 1}}, prepared{outcome: "recipient_not_found", target: "nobody_yet"}},
		{[]line{{"hoa", 1}, {"nobody_yet", 1}}, prepared{outcome: "recipient_not_found", target: "nobody_yet"}},
		{[]line{{"gia", 1}}, prepared{outcome: "self_transfer", target: "gia"}},
	} {
		if got, err := prepare(t.Context(), agent, digest, tc.lines...); err != nil || got != tc.want {
			t.Fatalf("%v: expected %+v, got %+v, %v", tc.lines, tc.want, got, err)
		}
	}
	many := make([]line, 21)
	for i := range many {
		many[i] = line{fmt.Sprintf("person_%d", i), 1}
	}
	for label, lines := range map[string][]line{
		"no line": {}, "21 lines": many, "the same person twice": {{"hoa", 1}, {"hoa", 2}},
		"more than one PIN approves": {{"hoa", 999999}, {"khoa", 2}}, "zero": {{"hoa", 0}}, "negative": {{"hoa", -1}},
		"too much": {{"hoa", 1000001}}, "an invalid name": {{"Hoa", 1}},
	} {
		_, err := prepare(t.Context(), agent, digest, lines...)
		refused(t, label, err, "22023")
	}
	for _, args := range []string{"NULL,ARRAY[1]", "ARRAY['hoa'],NULL", "ARRAY['hoa','khoa'],ARRAY[1]", "ARRAY[NULL],ARRAY[1]",
		"ARRAY['hoa'],ARRAY[NULL]", "'[0:0]={hoa}'::text[],ARRAY[1]", "ARRAY[['hoa','khoa']],ARRAY[1,2]"} {
		sql := "SELECT outcome FROM app.agent_prepare($1," + args + "::bigint[])"
		_, err := agent.Exec(t.Context(), sql, digest)
		refused(t, args, err, "22023")
	}
	f.exec("SELECT app.stop_writes('integrity')")
	_, err := prepare(t.Context(), agent, digest, lunch...)
	refused(t, "writes are stopped", err, "WS001")
	f.expect("no intent", "SELECT count(*)=0 FROM app.intents")
}

// PREP-01: at most five wait at once. Closed ones do not count.
func TestPREP01FiveOpen(t *testing.T) {
	f := setup(t)
	f.pins()
	digest, _ := f.connect(gia)
	app := f.as("wallet_app")
	var ids, keys [5]string
	for i := range ids {
		ids[i], keys[i] = f.open(digest, line{"hoa", int64(i + 1)})
	}
	full := func() {
		t.Helper()
		if p, err := prepare(t.Context(), f.db, digest, line{"hoa", 99}); err != nil || p != (prepared{outcome: "too_many_open"}) {
			t.Fatalf("expected no place for a sixth intent, got %+v, %v", p, err)
		}
	}
	full()
	if p, err := prepare(t.Context(), f.db, digest, line{"hoa", 3}); err != nil || p.outcome != "open" || p.id != ids[2] {
		t.Fatalf("a repeated call needs no new place, got %+v, %v", p, err)
	}
	foreign, _ := f.connect(hoa)
	f.open(foreign, line{"gia", 1})

	if state, err := dismiss(t.Context(), app, gia, ids[0]); err != nil || state != "dismissed" {
		t.Fatalf("expected dismissed, got %q, %v", state, err)
	}
	f.open(digest, line{"hoa", 11})
	full()
	f.expire(ids[1])
	f.open(digest, line{"hoa", 12})
	full()
	f.confirm(gia, keys[2], "posted", line{"hoa", 3})
	f.open(digest, line{"hoa", 13})
	full()

	// An expired intent is not found again, and it never comes back to life: a
	// forgotten one would let its key through as an ordinary payment.
	if p, err := prepare(t.Context(), f.db, digest, line{"hoa", 2}); err != nil || p.outcome != "too_many_open" {
		t.Fatalf("expected no place, got %+v, %v", p, err)
	}
	refused(t, "the key of an expired intent", claim(t.Context(), app, gia, keys[1], line{"hoa", 2}), "IT001")
	refused(t, "the key of a dismissed intent", claim(t.Context(), app, gia, keys[0], line{"hoa", 1}), "IT001")
}

// Two assistants ask for the fifth place, or for the same payment, at once.
func TestPREP01ParallelPrepare(t *testing.T) {
	for _, tc := range []struct {
		name          string
		open          int
		first, second line
		want          string
	}{
		{"last_place", 4, line{"hoa", 100}, line{"hoa", 200}, "too_many_open"},
		{"same_payment", 0, line{"hoa", 100}, line{"hoa", 100}, "open"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			one, _ := f.connect(gia)
			two, _ := f.connect(gia)
			for i := range tc.open {
				f.open(one, line{"hoa", int64(i + 1)})
			}
			tx, err := f.as("wallet_agent").Begin(t.Context())
			must(t, err)
			if p, err := prepare(t.Context(), tx, one, tc.first); err != nil || p.outcome != "created" {
				t.Fatalf("expected a new intent, got %+v, %v", p, err)
			}
			second := f.as("wallet_agent")
			waits, result := f.background(second, func(ctx context.Context) (string, error) {
				p, err := prepare(ctx, second, two, tc.second)
				return p.outcome, err
			})
			waits("the second assistant")
			must(t, tx.Commit(t.Context()))
			if got, err := result(); err != nil || got != tc.want {
				t.Fatalf("expected %s, got %q, %v", tc.want, got, err)
			}
			f.expect("no intent too many", "SELECT count(*)=$1 FROM app.intents", tc.open+1)
		})
	}
}

// PREP-01: the state comes from the ledger. A payment under the key of an intent
// counts, although nothing was written to the intent.
func TestPREP01State(t *testing.T) {
	f := setup(t)
	f.pins()
	digest, token := f.connect(gia)
	foreign, _ := f.connect(hoa)
	paid, paidKey := f.open(digest, dinner...)
	denied, deniedKey := f.open(digest, line{"khoa", 900000})
	single, singleKey := f.open(digest, lunch...)
	late, _ := f.open(digest, line{"hoa", 7})
	gone, _ := f.open(digest, line{"hoa", 8})
	f.wantState(digest, paid, "awaiting  0")
	f.wantState(foreign, paid, "none")
	f.wantState(digest, "30000000-0000-4000-8000-000000000001", "none")

	for _, p := range []struct {
		key, want string
		lines     []line
	}{{paidKey, "posted", dinner}, {deniedKey, "insufficient_funds", []line{{"khoa", 900000}}}, {singleKey, "posted", lunch}} {
		f.confirm(gia, p.key, p.want, p.lines...)
	}
	f.expire(late)
	_, err := dismiss(t.Context(), f.as("wallet_app"), gia, gone)
	must(t, err)
	check := func() {
		t.Helper()
		f.wantState(digest, paid, "posted  2")
		f.wantState(digest, denied, "refused insufficient_funds 0")
		f.wantState(digest, single, "posted  1")
		f.wantState(digest, late, "expired  0")
		f.wantState(digest, gone, "dismissed  0")
	}
	check()
	// Neither time nor the user changes a payment afterwards.
	f.expire(paid)
	f.exec("UPDATE app.intents SET dismissed_at=clock_timestamp() WHERE id=ANY($1::uuid[])", []string{denied, single})
	check()
	f.expect("the payments behind it", `SELECT i.transaction_ids @> array_agg(d.id) AND count(*)=2 FROM app.decisions d,
        app.agent_intent($1,$2) i WHERE d.debit=$3 AND d.amount IN (250000,120000) GROUP BY i.transaction_ids`, digest, paid, gia)

	// Ending the connection leaves its intents to the user and tells it nothing more.
	waiting, _ := f.open(digest, line{"hoa", 9})
	f.exec("SELECT app.revoke_agent_token($1,$2)", f.session(gia), token)
	f.expect("the token is gone", "SELECT count(*)=0 FROM app.agent_tokens WHERE id=$1", token)
	var none string
	refused(t, "a dead token asks", f.as("wallet_agent").QueryRow(t.Context(), "SELECT state FROM app.agent_intent($1,$2)", digest, waiting).Scan(&none), "AG001")
	_, err = prepare(t.Context(), f.as("wallet_agent"), digest, line{"hoa", 10})
	refused(t, "a dead token prepares", err, "AG001")
	next, _ := f.connect(gia)
	f.wantState(next, waiting, "awaiting  0")
}

// PREP-01: replace the assistant with a hostile program that holds two valid
// tokens. Whatever it calls, in any order, no money and no ledger row changes.
func TestPREP01Hostile(t *testing.T) {
	f := setup(t)
	f.pins()
	f.story()
	mine, _ := f.connect(gia)
	other, _ := f.connect(hoa)
	const ledger = `SELECT md5(concat((SELECT string_agg(d::text,'|' ORDER BY d.seq) FROM app.decisions d),
        (SELECT string_agg(a::text,'|' ORDER BY a.id) FROM app.accounts a), (SELECT count(*) FROM app.batches)))`
	var before, after string
	must(t, f.db.QueryRow(t.Context(), ledger).Scan(&before))

	seed := rand.Uint64()
	t.Logf("seed %d", seed)
	r := rand.New(rand.NewPCG(seed, 6))
	agent := f.as("wallet_agent")
	strangers := []string{gia, cash, "30000000-0000-4000-8000-000000000001"}
	first, _ := f.open(mine, lunch...)
	second, _ := f.open(other, line{"gia", 5})
	intents := []string{first, second}
	names := []string{"gia", "hoa", "khoa", "khoa", "nobody", "Hoa"}
	amounts := []int64{1, 1000, 2000, 3000, 1000000, 1000001, -5}
	answered := map[string]int{}
	for range 1500 {
		digest := [][]byte{mine, other, random()}[r.IntN(3)]
		id := intents[r.IntN(len(intents))]
		if r.IntN(4) == 0 {
			id = strangers[r.IntN(len(strangers))]
		}
		lines := make([]line, 1+r.IntN(3))
		for i := range lines {
			lines[i] = line{names[r.IntN(len(names))], amounts[r.IntN(len(amounts))]}
		}
		targets, sums := split(lines)
		calls := []struct {
			name, sql string
			args      []any
		}{
			{"prepare", "SELECT outcome FROM app.agent_prepare($1,$2,$3)", []any{digest, targets, sums}},
			{"intent", "SELECT state FROM app.agent_intent($1,$2)", []any{digest, id}},
			{"identity", "SELECT handle FROM app.agent_identity($1)", []any{digest}},
			{"recipients", "SELECT handle FROM app.agent_recipients($1,$2)", []any{digest, targets[0]}},
			{"balance", "SELECT balance FROM app.agent_balance($1)", []any{digest}},
			{"summary", "SELECT sent FROM app.agent_summary($1,'2026-11-01','2026-12-31','UTC','none')", []any{digest}},
			{"list", "SELECT id::text FROM app.agent_transactions($1,NULL,NULL,NULL,NULL,NULL,20)", []any{digest}},
			{"claim", "SELECT app.claim_intent($1,$2,$3,$4)::text", []any{gia, id, targets, sums}},
			{"dismiss", "SELECT app.dismiss_intent($1,$2)", []any{gia, id}},
			{"send", "SELECT outcome FROM app.send($1,$2,$3,$4,1)", []any{gia, id, targets[0], sums[0]}},
			{"batch", "SELECT outcome FROM app.send_batch($1,$2,$3,$4,1)", []any{gia, id, targets, sums}},
		}
		c := calls[r.IntN(len(calls))]
		rows, _ := agent.Query(t.Context(), c.sql, c.args...) // CollectRows returns its error
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err == nil && len(got) > 0 {
			answered[c.name]++
		}
		if slices.Contains([]string{"claim", "dismiss", "send", "batch"}, c.name) {
			refused(t, c.name, err, "42501")
		}
		rows, err = f.db.Query(t.Context(), "SELECT id::text FROM app.intents")
		must(t, err)
		intents, err = pgx.CollectRows(rows, pgx.RowTo[string])
		must(t, err)
	}
	for _, name := range []string{"prepare", "intent", "balance", "list", "recipients"} {
		if answered[name] == 0 {
			t.Errorf("control: %s never succeeded", name)
		}
	}
	must(t, f.db.QueryRow(t.Context(), ledger).Scan(&after))
	if before != after {
		t.Fatal("the assistant changed the ledger")
	}
	f.expect("at most five open for each of two users", "SELECT count(*) BETWEEN 3 AND 10 FROM app.intents")
}

// PREP-01: the wallet login cannot rewrite an intent either.
func TestPREP01WalletRole(t *testing.T) {
	f := setup(t)
	digest, _ := f.connect(gia)
	f.open(digest, lunch...)
	app := f.as("wallet_app")
	for _, sql := range []string{
		"UPDATE app.intents SET expires_at=now()+interval '1 day'", "DELETE FROM app.intents",
		"UPDATE app.intent_lines SET amount=1", "DELETE FROM app.intent_lines",
		"INSERT INTO app.intent_lines SELECT intent_id,2,'khoa',1 FROM app.intent_lines",
		"SELECT * FROM app.agent_prepare('\\x00',ARRAY['hoa'],ARRAY[1]::bigint[])",
	} {
		_, err := app.Exec(t.Context(), sql)
		refused(t, sql, err, "42501")
	}
}

// PREP-02: a claim admits exactly the stored lines, for its owner only.
func TestPREP02Content(t *testing.T) {
	f := setup(t)
	f.pins()
	digest, _ := f.connect(gia)
	_, key := f.open(digest, dinner...)
	app := f.as("wallet_app")
	for label, lines := range map[string][]line{
		"another amount":  {{"hoa", 250001}, {"khoa", 120000}},
		"another person":  {{"gia", 250000}, {"khoa", 120000}},
		"swapped amounts": {{"hoa", 120000}, {"khoa", 250000}},
		"another order":   {dinner[1], dinner[0]},
		"one line less":   {dinner[0]},
		"one line more":   {dinner[0], dinner[1], {"gia", 1}},
	} {
		refused(t, label, claim(t.Context(), app, gia, key, lines...), "IT002")
	}
	must(t, claim(t.Context(), app, gia, key, dinner...))
	// Keys belong to one payer, and an ordinary payment has no intent.
	must(t, claim(t.Context(), app, hoa, key, line{"khoa", 5}))
	must(t, claim(t.Context(), app, gia, "30000000-0000-4000-8000-000000000001", line{"khoa", 5}))
	f.confirm(gia, key, "posted", dinner...)
	f.sends(2)
	f.balances("630000 1250000 1120000")
}

// PREP-02: a paid intent keeps its answer after its time is over.
func TestPREP02RepeatAfterExpiry(t *testing.T) {
	f := setup(t)
	f.pins()
	digest, _ := f.connect(gia)
	id, key := f.open(digest, lunch...)
	first := f.confirm(gia, key, "posted", lunch...)
	f.expire(id)
	if again := f.confirm(gia, key, "posted", lunch...); again != first {
		t.Fatalf("expected the payment %s again, got %s", first, again)
	}
	if state, err := dismiss(t.Context(), f.as("wallet_app"), gia, id); err != nil || state != "posted" {
		t.Fatalf("expected posted, got %q, %v", state, err)
	}
	f.sends(1)
	f.balances("900000 1100000 1000000")
}

// PREP-02: the user declines in one tab while another tab is paying. The answer
// must be what happened to the money.
func TestPREP02DismissDuringConfirm(t *testing.T) {
	for _, tc := range []struct{ end, state, balances string }{
		{"commit", "posted", "900000 1100000 1000000"},
		{"rollback", "dismissed", "1000000 1000000 1000000"},
	} {
		t.Run(tc.end, func(t *testing.T) {
			f := setup(t)
			f.pins()
			digest, _ := f.connect(gia)
			id, key := f.open(digest, lunch...)
			tx, err := f.as("wallet_app").Begin(t.Context())
			must(t, err)
			must(t, claim(t.Context(), tx, gia, key, lunch...))
			_, _, err = send(t.Context(), tx, gia, key, lunch...)
			must(t, err)
			other := f.as("wallet_app")
			waits, result := f.background(other, func(ctx context.Context) (string, error) { return dismiss(ctx, other, gia, id) })
			waits("the other tab")
			_, err = tx.Exec(t.Context(), tc.end)
			must(t, err)
			if got, err := result(); err != nil || got != tc.state {
				t.Fatalf("expected %s, got %q, %v", tc.state, got, err)
			}
			f.expect("stored as dismissed only if it was", "SELECT (dismissed_at IS NOT NULL)=$2 FROM app.intents WHERE id=$1", id, tc.state == "dismissed")
			if tc.end == "rollback" {
				refused(t, "paying a dismissed intent", claim(t.Context(), other, gia, key, lunch...), "IT001")
			}
			f.balances(tc.balances)
		})
	}
}

// PREP-02: the same race the other way round.
func TestPREP02ConfirmDuringDismiss(t *testing.T) {
	for end, want := range map[string]string{"commit": "IT001", "rollback": ""} {
		t.Run(end, func(t *testing.T) {
			f := setup(t)
			f.pins()
			digest, _ := f.connect(gia)
			id, key := f.open(digest, lunch...)
			tx, err := f.as("wallet_app").Begin(t.Context())
			must(t, err)
			_, err = dismiss(t.Context(), tx, gia, id)
			must(t, err)
			other := f.as("wallet_app")
			waits, result := f.background(other, func(ctx context.Context) (string, error) { return "", claim(ctx, other, gia, key, lunch...) })
			waits("the payment")
			_, err = tx.Exec(t.Context(), end)
			must(t, err)
			if _, err := result(); code(err) != want || (want == "") != (err == nil) {
				t.Fatalf("expected SQLSTATE %q, got %v", want, err)
			}
		})
	}
}

// PREP-02: the time that counts is the one after the wait, not the one at which
// the transaction began.
func TestPREP02ExpiresWhileWaiting(t *testing.T) {
	f := setup(t)
	f.pins()
	digest, _ := f.connect(gia)
	id, key := f.open(digest, lunch...)
	f.exec("UPDATE app.intents SET created_at=clock_timestamp()-interval '29 minutes', expires_at=clock_timestamp()+interval '3 seconds' WHERE id=$1", id)
	hold, err := f.as("postgres").Begin(t.Context())
	must(t, err)
	_, err = hold.Exec(t.Context(), "SELECT FROM app.intents WHERE id=$1 FOR UPDATE", id)
	must(t, err)
	app := f.as("wallet_app")
	waits, result := f.background(app, func(ctx context.Context) (string, error) { return "", claim(ctx, app, gia, key, lunch...) })
	waits("the payment")
	f.expect("still open when the payment began", "SELECT expires_at>clock_timestamp() FROM app.intents WHERE id=$1", id)
	f.exec("SELECT pg_sleep(extract(epoch FROM expires_at-clock_timestamp())+0.1) FROM app.intents WHERE id=$1", id)
	must(t, hold.Commit(t.Context()))
	_, err = result()
	refused(t, "an intent that expired during the wait", err, "IT001")
}

// PREP-02: two tabs confirm. The second waits and gets the first one's payment.
func TestPREP02TwoTabs(t *testing.T) {
	for name, lines := range map[string][]line{"one_person": lunch, "two_people": dinner} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.pins()
			digest, _ := f.connect(gia)
			_, key := f.open(digest, lines...)
			tx, err := f.as("wallet_app").Begin(t.Context())
			must(t, err)
			must(t, claim(t.Context(), tx, gia, key, lines...))
			_, first, err := send(t.Context(), tx, gia, key, lines...)
			must(t, err)
			second := f.as("wallet_app")
			waits, result := f.background(second, func(ctx context.Context) (string, error) {
				if err := claim(ctx, second, gia, key, lines...); err != nil {
					return "", err
				}
				_, id, err := send(ctx, second, gia, key, lines...)
				return id, err
			})
			waits("the second tab")
			must(t, tx.Commit(t.Context()))
			if again, err := result(); err != nil || again != first {
				t.Fatalf("expected the payment %s, got %q, %v", first, again, err)
			}
			f.sends(len(lines))
		})
	}
}

// PREP-02: a connection that dies before its commit leaves the intent open.
func TestPREP02LostConnection(t *testing.T) {
	f := setup(t)
	f.pins()
	digest, _ := f.connect(gia)
	id, key := f.open(digest, lunch...)
	c := f.as("wallet_app")
	tx, err := c.Begin(t.Context())
	must(t, err)
	must(t, claim(t.Context(), tx, gia, key, lunch...))
	_, _, err = send(t.Context(), tx, gia, key, lunch...)
	must(t, err)
	f.exec("SELECT pg_terminate_backend($1)", int(c.PgConn().PID()))
	if tx.Commit(t.Context()) == nil {
		t.Fatal("the connection survived")
	}
	f.wantState(digest, id, "awaiting  0")
	f.confirm(gia, key, "posted", lunch...)
	f.sends(1)
}

// PREP-02: a payment locks the intent first and money after it. Preparing and
// declining must not wait for money, or the two orders could deadlock.
func TestPREP02NoMoneyLock(t *testing.T) {
	f := setup(t)
	digest, _ := f.connect(gia)
	id, _ := f.open(digest, lunch...)
	hold, err := f.as("postgres").Begin(t.Context())
	must(t, err)
	_, err = hold.Exec(t.Context(), "SELECT FROM app.accounts FOR UPDATE")
	must(t, err)
	agent, app := f.as("wallet_agent"), f.as("wallet_app")
	for _, c := range []*pgx.Conn{agent, app} {
		_, err := c.Exec(t.Context(), "SET lock_timeout='300ms'")
		must(t, err)
	}
	_, err = prepare(t.Context(), agent, digest, dinner...)
	must(t, err)
	state, err := dismiss(t.Context(), app, gia, id)
	must(t, err)
	if state != "dismissed" {
		t.Fatalf("expected dismissed, got %q", state)
	}
	must(t, hold.Rollback(t.Context()))
}

// PREP-02: declining twice, too late, or somebody else's intent.
func TestPREP02Dismiss(t *testing.T) {
	f := setup(t)
	digest, _ := f.connect(gia)
	id, _ := f.open(digest, lunch...)
	late, _ := f.open(digest, dinner...)
	f.expire(late)
	app := f.as("wallet_app")
	for _, step := range []struct{ label, owner, id, want string }{
		{"somebody else's", hoa, id, ""}, {"unknown", gia, "30000000-0000-4000-8000-000000000001", ""},
		{"open", gia, id, "dismissed"}, {"again", gia, id, "dismissed"}, {"expired", gia, late, "expired"},
	} {
		if got, err := dismiss(t.Context(), app, step.owner, step.id); err != nil || got != step.want {
			t.Fatalf("%s: expected %q, got %q, %v", step.label, step.want, got, err)
		}
	}
}

// PREP-01: a connection that the user ends while its call waits stores nothing
// and learns nothing, also when the same intent is already open.
func TestPREP01EndedWhileWaiting(t *testing.T) {
	for name, lines := range map[string][]line{"same": lunch, "new": {{"hoa", 7}}} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			one, _ := f.connect(gia)
			two, _ := f.connect(gia)
			tx, err := f.as("wallet_agent").Begin(t.Context())
			must(t, err)
			if p, err := prepare(t.Context(), tx, one, lunch...); err != nil || p.outcome != "created" {
				t.Fatalf("expected a new intent, got %+v, %v", p, err)
			}
			second := f.as("wallet_agent")
			waits, result := f.background(second, func(ctx context.Context) (string, error) {
				p, err := prepare(ctx, second, two, lines...)
				return p.outcome, err
			})
			waits("the ended assistant")
			f.exec("DELETE FROM app.agent_tokens WHERE token_digest=$1", two)
			must(t, tx.Commit(t.Context()))
			_, err = result()
			refused(t, "an ended connection", err, "AG001")
			f.expect("only the first intent", "SELECT count(*)=1 FROM app.intents")
		})
	}
}
