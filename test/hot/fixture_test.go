// nexxo-fp: ee533b93
// Package hot_test covers wallets whose incoming money is split into shards, and
// batches, which lock many wallets and shards at once. It calls the ledger
// once per payment, because the retries of the application would hide a deadlock.
package hot_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The shop has the lowest ID and the kiosk the highest. Wallet rows are locked
// in ID order, so some deadlocks need the busy wallet on one side of the other.
const (
	shop  = "10000000-0000-4000-8000-000000000001"
	alice = "10000000-0000-4000-8000-000000000002"
	binh  = "10000000-0000-4000-8000-000000000003"
	chi   = "10000000-0000-4000-8000-000000000004"
	kiosk = "10000000-0000-4000-8000-000000000009"
)

var names = map[string]string{shop: "shop", alice: "alice", binh: "binh", chi: "chi", kiosk: "kiosk"}

// loadLimit ends a load test on a slow machine. Until then the test goes on
// after its usual time, because too little load proves nothing.
const loadLimit = 25 * time.Second

type fixture struct {
	t    *testing.T
	name string
	db   *pgx.Conn // superuser, an observer outside the application
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) *fixture {
	t.Helper()
	if os.Getenv("HOT_DISPOSABLE_PG") != "1" {
		t.Skip("run sh test/hot/postgres.sh on disposable PostgreSQL")
	}
	ctx := t.Context()
	admin, err := pgx.Connect(ctx, "host=/tmp sslmode=disable user=postgres dbname=postgres")
	must(t, err)
	defer admin.Close(ctx)
	var isolated bool
	must(t, admin.QueryRow(ctx, `SELECT current_setting('listen_addresses')='' AND
        current_setting('cluster_name')='wallet_hot'`).Scan(&isolated))
	if !isolated {
		t.Fatal("expected the disposable cluster of this suite")
	}
	f := &fixture{t: t, name: "hot_" + strings.ToLower(rand.Text())}
	_, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{f.name}.Sanitize()+" TEMPLATE hot_base")
	must(t, err)
	f.db = f.connect("postgres")
	for id, name := range names {
		f.exec("INSERT INTO app.users(id,handle,password_phc) VALUES($1,$2,'synthetic')", id, name)
	}
	// The runtime trusts the application to have compared the PIN of version 1.
	f.exec("INSERT INTO app.transfer_pins(user_id,pin_phc,version,tries) SELECT id,'synthetic',1,0 FROM app.users")
	return f
}

func (f *fixture) connect(user string) *pgx.Conn {
	f.t.Helper()
	c, err := pgx.Connect(f.t.Context(), "host=/tmp sslmode=disable user="+user+" dbname="+f.name)
	must(f.t, err)
	f.t.Cleanup(func() { c.Close(context.Background()) })
	return c
}

// app connects as the runtime role with the time limits of the application.
func (f *fixture) app() *pgx.Conn {
	f.t.Helper()
	c := f.connect("wallet_app")
	run(f.t, c, "SET lock_timeout='2s'; SET statement_timeout='2500ms'")
	return c
}

// hurried gives up on a lock early. It shows that something would have waited.
func (f *fixture) hurried() *pgx.Conn {
	f.t.Helper()
	c := f.connect("wallet_app")
	run(f.t, c, "SET lock_timeout='300ms'")
	return c
}

func run(t *testing.T, c *pgx.Conn, sql string, args ...any) {
	t.Helper()
	_, err := c.Exec(t.Context(), sql, args...)
	must(t, err)
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	run(f.t, f.db, sql, args...)
}

func (f *fixture) number(sql string, args ...any) (n int64) {
	f.t.Helper()
	must(f.t, f.db.QueryRow(f.t.Context(), sql, args...).Scan(&n))
	return n
}

func (f *fixture) same(label string, want, got int64) {
	f.t.Helper()
	if want != got {
		f.t.Fatalf("%s: expected %d, got %d", label, want, got)
	}
}

func state(err error) string {
	var e *pgconn.PgError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// newKey returns a random intent key, a UUID of version 4.
func newKey() string {
	var b [16]byte
	rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type decision struct{ outcome, id string }

func pay(ctx context.Context, c *pgx.Conn, from, to string, amount int64, key string) (d decision, err error) {
	var id *string
	err = c.QueryRow(ctx, "SELECT outcome,decision_id::text FROM app.send($1,$2,$3,$4,1)", from, key, to, amount).Scan(&d.outcome, &id)
	if id != nil {
		d.id = *id
	}
	return d, err
}

// settle makes one attempt and requires its outcome.
func settle(t *testing.T, c *pgx.Conn, from, to string, amount int64, key, want string) decision {
	t.Helper()
	d, err := pay(t.Context(), c, from, to, amount, key)
	if err != nil || d.outcome != want {
		t.Fatalf("%s pays %s %d: expected %s, got %q, %v", names[from], to, amount, want, d.outcome, err)
	}
	return d
}

// mark is what the owner does by hand.
func (f *fixture) mark(wallet string, shards int) {
	f.t.Helper()
	c := f.connect("wallet_migrator")
	run(f.t, c, "SET ROLE wallet_owner")
	run(f.t, c, "SELECT app.mark_busy($1,$2)", wallet, shards)
}

// place splits the current balance of a wallet between its row and its first
// shards. It moves money inside one wallet, so the ledger stays the same.
func (f *fixture) place(wallet string, row int64, shards ...int64) {
	f.t.Helper()
	total := row
	for _, amount := range shards {
		total += amount
	}
	f.same("money placed", f.balance(wallet), total)
	f.exec("UPDATE app.accounts SET balance=$2 WHERE id=$1", wallet, row)
	f.exec("UPDATE app.balance_shards SET balance=0 WHERE wallet=$1", wallet)
	for i, amount := range shards {
		f.exec("UPDATE app.balance_shards SET balance=$3 WHERE wallet=$1 AND shard=$2", wallet, i, amount)
	}
	f.same("money in shards", total-row, f.sharded(wallet))
}

func (f *fixture) balance(wallet string) int64 {
	f.t.Helper()
	return f.number("SELECT balance FROM app.wallets WHERE id=$1", wallet)
}

func (f *fixture) row(wallet string) int64 {
	f.t.Helper()
	return f.number("SELECT balance FROM app.accounts WHERE id=$1", wallet)
}

func (f *fixture) sharded(wallet string) int64 {
	f.t.Helper()
	return f.number("SELECT COALESCE(sum(balance),0)::bigint FROM app.balance_shards WHERE wallet=$1", wallet)
}

// ledger recomputes every wallet from raw decisions, without the views or the
// trigger, and compares it with row plus shards and with what the owner sees.
// It also requires every running balance in seq order to stay above zero.
func (f *fixture) ledger(sends int64) {
	f.t.Helper()
	f.same("stored sends", sends, f.number("SELECT count(*) FROM app.decisions WHERE kind='send'"))
	f.same("write stops", 0, f.number("SELECT count(*) FROM app.write_stops"))
	f.same("money in all wallets", 0, f.number(`SELECT (sum(balance)-count(*)*1000000)::bigint FROM app.wallets`))
	f.same("wallets that differ from the ledger", 0, f.number(`
        WITH running AS (
            SELECT m.wallet, m.delta, sum(m.delta) OVER (PARTITION BY m.wallet ORDER BY d.seq) AS balance
            FROM app.decisions d CROSS JOIN LATERAL (VALUES (d.debit,-d.amount),(d.credit,d.amount)) m(wallet,delta)
            WHERE d.outcome='posted'
        ), ledger AS (
            SELECT wallet, sum(delta) AS total, min(balance) AS lowest FROM running GROUP BY wallet
        )
        SELECT count(*) FROM app.accounts a LEFT JOIN ledger l ON l.wallet=a.id
        WHERE a.owner_id IS NOT NULL AND (l.total IS NULL OR l.lowest<0
            OR a.balance+COALESCE((SELECT sum(s.balance) FROM app.balance_shards s WHERE s.wallet=a.id),0)<>l.total
            OR (SELECT w.balance FROM app.wallets w WHERE w.id=a.id) IS DISTINCT FROM l.total)`))
}

// holdShards locks all shards of a wallet until the returned function runs.
func (f *fixture) holdShards(wallet string) (release func()) {
	f.t.Helper()
	c := f.connect("postgres")
	run(f.t, c, "BEGIN")
	run(f.t, c, "SELECT FROM app.balance_shards WHERE wallet=$1 FOR UPDATE", wallet)
	return func() {
		f.t.Helper()
		run(f.t, c, "ROLLBACK")
	}
}

// call runs one statement in the background, so the test can watch it wait.
type call struct {
	f    *fixture
	pid  uint32
	done chan struct{}
	decision
	err error
}

func (f *fixture) start(c *pgx.Conn, statement func(context.Context) (decision, error)) *call {
	r := &call{f: f, pid: c.PgConn().PID(), done: make(chan struct{})}
	ctx := f.t.Context()
	go func() {
		defer close(r.done)
		r.decision, r.err = statement(ctx)
	}()
	f.t.Cleanup(func() { <-r.done })
	return r
}

func (f *fixture) startPay(from, to string, amount int64) *call {
	f.t.Helper()
	c := f.app()
	return f.start(c, func(ctx context.Context) (decision, error) { return pay(ctx, c, from, to, amount, newKey()) })
}

// waits returns once PostgreSQL confirms that another session holds this one back.
func (r *call) waits(label string) {
	r.f.t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if r.f.number("SELECT cardinality(pg_blocking_pids($1))", int32(r.pid)) > 0 {
			return
		}
		select {
		case <-r.done:
			r.f.t.Fatalf("%s: did not wait, got %q, %v", label, r.outcome, r.err)
		default:
		}
	}
	r.f.t.Fatalf("%s: neither waited nor finished", label)
}

func (r *call) posted(label string) {
	r.f.t.Helper()
	<-r.done
	if r.err != nil || r.outcome != "posted" {
		r.f.t.Fatalf("%s: expected posted in one attempt, got %q, %v", label, r.outcome, r.err)
	}
}
