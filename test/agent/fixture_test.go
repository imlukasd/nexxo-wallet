// nexxo-fp: 36732557
// Package agent_test checks what the database lets an AI assistant do, without
// the application in between. Expected numbers were worked out by hand from the
// approved brief.
package agent_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	socket = "host=/tmp sslmode=disable user="
	gia    = "10000000-0000-4000-8000-000000000001"
	hoa    = "10000000-0000-4000-8000-000000000002"
	khoa   = "10000000-0000-4000-8000-000000000003"
	cash   = "00000000-0000-0000-0000-000000000000"
	vn     = "Asia/Ho_Chi_Minh"
)

type fixture struct {
	t    *testing.T
	name string
	db   *pgx.Conn // superuser, an observer outside every runtime role
}

func setup(t *testing.T) *fixture {
	t.Helper()
	if os.Getenv("AGENT_DISPOSABLE_PG") != "1" {
		t.Skip("run sh test/agent/postgres.sh on disposable PostgreSQL")
	}
	ctx := t.Context()
	admin, err := pgx.Connect(ctx, socket+"postgres dbname=postgres")
	must(t, err)
	defer admin.Close(ctx)
	var isolated bool
	must(t, admin.QueryRow(ctx, `SELECT current_setting('listen_addresses')='' AND
        current_setting('cluster_name')='wallet_agent'`).Scan(&isolated))
	if !isolated {
		t.Fatal("expected the disposable agent cluster")
	}
	f := &fixture{t: t, name: "agent_" + strings.ToLower(rand.Text())}
	_, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{f.name}.Sanitize()+" TEMPLATE agent_base")
	must(t, err)
	f.db = f.as("postgres")
	for id, handle := range map[string]string{gia: "gia", hoa: "hoa", khoa: "khoa"} {
		f.exec("INSERT INTO app.users(id,handle,password_phc) VALUES($1,$2,'unused')", id, handle)
	}
	f.exec("UPDATE app.decisions SET recorded_at='2026-11-01T00:00:00Z' WHERE kind='seed'")
	return f
}

// as opens a connection under one of the database roles.
func (f *fixture) as(role string) *pgx.Conn {
	f.t.Helper()
	c, err := pgx.Connect(f.t.Context(), socket+role+" dbname="+f.name)
	must(f.t, err)
	f.t.Cleanup(func() { c.Close(context.Background()) })
	return c
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	_, err := f.db.Exec(f.t.Context(), sql, args...)
	must(f.t, err)
}

func code(err error) string {
	var e *pgconn.PgError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func refused(t *testing.T, label string, err error, want string) {
	t.Helper()
	if code(err) != want {
		t.Fatalf("%s: expected SQLSTATE %s, got %v", label, want, err)
	}
}

// pay stores one payment at a chosen time, as the ledger would have.
func (f *fixture) pay(from, to, target, amount, outcome, at string) string {
	f.t.Helper()
	var id string
	must(f.t, f.db.QueryRow(f.t.Context(), `INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome,recorded_at)
        VALUES('send',$1,$2,gen_random_uuid(),$3,$4::bigint,$5,$6) RETURNING id::text`,
		from, to, target, amount, outcome, at).Scan(&id))
	return id
}

// story is the worked example of the brief. In Viet Nam the second payment
// belongs to December, in UTC to November.
func (f *fixture) story() (foreign string) {
	f.pay(gia, hoa, "hoa", "250000", "posted", "2026-11-30T16:30:00Z")
	f.pay(gia, khoa, "khoa", "30000", "posted", "2026-11-30T17:30:00Z")
	f.pay(hoa, gia, "gia", "50000", "posted", "2026-12-05T03:00:00Z")
	// Neither of these belongs in an answer to gia.
	foreign = f.pay(hoa, khoa, "khoa", "70000", "posted", "2026-12-06T03:00:00Z")
	f.pay(gia, hoa, "hoa", "900000", "insufficient_funds", "2026-12-07T03:00:00Z")
	return foreign
}

// session signs a user in and returns the digest of the session.
func (f *fixture) session(user string) []byte {
	f.t.Helper()
	digest := random()
	f.exec(`INSERT INTO app.sessions(token_digest,user_id,auth_version)
        SELECT $1,id,auth_version FROM app.users WHERE id=$2`, digest, user)
	return digest
}

func random() []byte {
	digest := sha256.Sum256([]byte(rand.Text()))
	return digest[:]
}

// connect creates a token the way the wallet does and returns its digest.
func (f *fixture) connect(user string) (digest []byte, id string) {
	f.t.Helper()
	digest = random()
	must(f.t, f.as("wallet_app").QueryRow(f.t.Context(), `SELECT id::text FROM app.create_agent_token($1,
        (SELECT auth_version FROM app.users WHERE id=$2),$3,'Claude')`, f.session(user), user, digest).Scan(&id))
	return digest, id
}

type entry struct {
	id, direction, amount string
	counterparty          *string
	at                    time.Time
}

// list asks for one page of 20. A nil argument means no filter.
func list(ctx context.Context, c *pgx.Conn, digest []byte, direction, counterparty, from, to, before any) ([]entry, error) {
	rows, err := c.Query(ctx, `SELECT id::text,direction,amount,counterparty,recorded_at
        FROM app.agent_transactions($1,$2,$3,$4,$5,$6,20)`, digest, direction, counterparty, from, to, before)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (e entry, err error) {
		return e, row.Scan(&e.id, &e.direction, &e.amount, &e.counterparty, &e.at)
	})
}

// total is one line of a summary: label, sent, count, received, count, opening credit.
type total struct {
	label                    string
	sent, received, opening  string
	sentCount, receivedCount int
}

func summary(ctx context.Context, c *pgx.Conn, digest []byte, from, to any, zone, group string) ([]total, error) {
	rows, err := c.Query(ctx, `SELECT label,sent,sent_count,received,received_count,opening
        FROM app.agent_summary($1,$2,$3,$4,$5)`, digest, from, to, zone, group)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (s total, err error) {
		return s, row.Scan(&s.label, &s.sent, &s.sentCount, &s.received, &s.receivedCount, &s.opening)
	})
}
