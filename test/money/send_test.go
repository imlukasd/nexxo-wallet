// nexxo-fp: d10d8ad2
package money_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	k2          = "20000000-0000-4000-8000-000000000002"
	k3          = "20000000-0000-4000-8000-000000000003"
	transferSQL = `SELECT outcome, decision_id::text FROM app.send($1::uuid,$2::uuid,$3::text,$4::bigint)`
	beginSend   = `BEGIN ISOLATION LEVEL READ COMMITTED;
        SET LOCAL lock_timeout='6s'; SET LOCAL statement_timeout='8s'`
)

// Clone the opening-only fixture. No case can fund the next one, and
// destructive controls only affect disposable copies.
type fixture struct {
	db            string
	app, observer *pgx.Conn
}

func newFixture(t *testing.T, admin *pgx.Conn, name string) fixture {
	t.Helper()
	run(t, admin, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" TEMPLATE wallet")
	observer := connect(t, name, "postgres")
	run(t, observer, "SET default_transaction_read_only=on")
	inventory(t, observer, 3)
	app := connect(t, name, "wallet_app")
	check(t, app, "runtime caller", `SELECT current_user='wallet_app' AND session_user='wallet_app'`)
	return fixture{name, app, observer}
}

type reply struct {
	Outcome string
	ID      *string
}

func callSend(ctx context.Context, c *pgx.Conn, s expectedSend) (reply, error) {
	rows, err := c.Query(ctx, transferSQL, s.Actor, s.Key, s.Target, s.Amount)
	if err != nil {
		return reply{}, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[reply])
}

func verifyReply(t *testing.T, expected expectedSend, r reply, err error) expectedSend {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if r.Outcome != expected.Outcome {
		t.Fatalf("expected %s, got %s", expected.Outcome, r.Outcome)
	}
	if expected.Outcome == "key_reused" {
		if r.ID != nil {
			t.Fatal("key mismatch returned a decision ID")
		}
		return expected
	}
	if r.ID == nil || *r.ID == "" {
		t.Fatal("missing decision ID")
	}
	if expected.ID != "" && *r.ID != expected.ID {
		t.Fatal("replay changed decision ID")
	}
	expected.ID = *r.ID
	return expected
}

func decide(t *testing.T, c *pgx.Conn, s expectedSend) expectedSend {
	t.Helper()
	run(t, c, beginSend)
	r, err := callSend(t.Context(), c, s)
	return verifyReply(t, s, r, err)
}

func commitSend(t *testing.T, c *pgx.Conn, s expectedSend) expectedSend {
	t.Helper()
	result := decide(t, c, s)
	run(t, c, "COMMIT")
	return result
}

func observe(t *testing.T, f fixture, want []expectedSend, a, b, c int64) {
	t.Helper()
	run(t, f.observer, "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY")
	requireClean(t, f.observer, want)
	run(t, f.observer, "COMMIT")
	for i, id := range []string{alice, bob, carol} {
		check(t, f.app, "balance for "+id, `SELECT
            COALESCE(sum(amount) FILTER (WHERE side='credit'),0)
            - COALESCE(sum(amount) FILTER (WHERE side='debit'),0)=$2::bigint
            FROM app.postings WHERE account_id=$1`, id, []int64{a, b, c}[i])
		check(t, f.app, "stored balance for "+id, `SELECT balance=$2::bigint FROM app.wallets WHERE id=$1`, id, []int64{a, b, c}[i])
	}
}

func testWriter(t *testing.T, admin *pgx.Conn) {
	f := newFixture(t, admin, "writer")
	first := expectedSend{"", alice, key, "bob", bob, "posted", 120000}
	// D01 and B09. Prove the runtime can actually call the writer.
	pending := decide(t, f.app, first)
	check(t, f.app, "uncommitted receipt", `SELECT count(*)=1 FROM app.receipts WHERE id=$1`, pending.ID)
	requireClean(t, f.observer, nil)
	run(t, f.app, "ROLLBACK")
	observe(t, f, nil, 1000000, 1000000, 1000000)

	t.Run("DB01_grants_and_arguments", func(t *testing.T) {
		testWriterBoundary(t, newFixture(t, admin, "boundary"))
	})
	t.Run("DB02_balances_and_replay", func(t *testing.T) {
		one := commitSend(t, f.app, first)
		observe(t, f, []expectedSend{one}, 880000, 1120000, 1000000)
		commitSend(t, f.app, one)
		commitSend(t, f.app, expectedSend{"", alice, key, "bob", bob, "key_reused", 120001})
		commitSend(t, f.app, expectedSend{"", alice, key, "carol", carol, "key_reused", 120000})
		observe(t, f, []expectedSend{one}, 880000, 1120000, 1000000)

		two := commitSend(t, f.app, expectedSend{"", alice, k2, "bob", bob, "posted", 880000})
		observe(t, f, []expectedSend{one, two}, 0, 2000000, 1000000)
		denied := commitSend(t, f.app, expectedSend{"", alice, k3, "bob", bob, "insufficient_funds", 1})
		commitSend(t, f.app, one)
		observe(t, f, []expectedSend{one, two, denied}, 0, 2000000, 1000000)

		// The same key is independent for Bob. New funds cannot change a denial.
		incoming := commitSend(t, f.app, expectedSend{"", bob, key, "alice", alice, "posted", 1})
		commitSend(t, f.app, denied)
		observe(t, f, []expectedSend{one, two, denied, incoming}, 1, 1999999, 1000000)
	})
	t.Run("DB02_denials_and_max", func(t *testing.T) {
		f := newFixture(t, admin, "denials")
		missing := commitSend(t, f.app, expectedSend{"", alice, key, "nobody", "", "recipient_not_found", 10})
		self := commitSend(t, f.app, expectedSend{"", alice, k2, "alice", "", "self_transfer", 10})
		commitSend(t, f.app, missing)
		commitSend(t, f.app, self)
		observe(t, f, []expectedSend{missing, self}, 1000000, 1000000, 1000000)
		max := commitSend(t, f.app, expectedSend{"", alice, k3, "bob", bob, "posted", 1000000})
		observe(t, f, []expectedSend{missing, self, max}, 0, 2000000, 1000000)
	})
	testIntegrityFailures(t, admin)
	testWalletLocks(t, admin)
	t.Run("STOP02_write_stop", func(t *testing.T) { testWriteStop(t, admin) })
}

func testWriterBoundary(t *testing.T, f fixture) {
	check(t, f.app, "only send and the named narrow functions are callable", `SELECT
        p.prosecdef AND p.provolatile='v' AND NOT r.rolsuper AND NOT r.rolcanlogin
        AND p.proowner='wallet_owner'::regrole AND l.lanname='plpgsql'
        AND COALESCE('search_path=pg_catalog, pg_temp'=ANY(p.proconfig),false)
        AND has_function_privilege(p.oid,'EXECUTE')
        AND NOT has_function_privilege(p.oid,'EXECUTE WITH GRANT OPTION')
        AND NOT EXISTS (SELECT FROM aclexplode(COALESCE(p.proacl,acldefault('f',p.proowner))) a
            WHERE a.grantee=0 AND a.privilege_type='EXECUTE')
        AND NOT EXISTS (SELECT FROM pg_proc x WHERE x.pronamespace=p.pronamespace
            AND x.oid NOT IN (p.oid,'app.stop_writes(text)'::regprocedure,
                'app.touch_session(bytea)'::regprocedure,'app.end_sessions(bytea,integer)'::regprocedure,
                'app.change_password(bytea,integer,text,bytea)'::regprocedure,
                'app.send(uuid,uuid,text,bigint,integer)'::regprocedure,
                'app.send_batch(uuid,uuid,text[],bigint[],integer)'::regprocedure,'app.set_pin(bytea,integer,text)'::regprocedure,
                'app.create_agent_token(bytea,integer,bytea,text)'::regprocedure,'app.revoke_agent_token(bytea,uuid)'::regprocedure,
                'app.approve_grant(bytea,integer,bytea,text,text,text,bytea,boolean)'::regprocedure,
                'app.redeem_code(bytea,text,text,bytea,bytea,bytea,bytea)'::regprocedure,'app.refresh_grant(text,bytea,bytea,bytea,bytea)'::regprocedure,
                'app.claim_intent(uuid,uuid,text[],bigint[])'::regprocedure,'app.dismiss_intent(uuid,uuid)'::regprocedure,
                'app.reserve_pin_try(uuid)'::regprocedure,'app.clear_pin_tries(uuid,integer,integer)'::regprocedure) AND has_function_privilege(x.oid,'EXECUTE'))
        AND NOT EXISTS (SELECT FROM pg_proc x WHERE x.pronamespace=p.pronamespace AND has_function_privilege(x.oid,'EXECUTE')
            AND (NOT x.prosecdef OR x.proowner<>p.proowner OR 'search_path=pg_catalog, pg_temp'<>ALL(COALESCE(x.proconfig,'{}'))
                OR EXISTS (SELECT FROM aclexplode(COALESCE(x.proacl,acldefault('f',x.proowner))) a WHERE a.grantee=0)))
        FROM pg_proc p JOIN pg_roles r ON r.oid=p.proowner JOIN pg_language l ON l.oid=p.prolang
        WHERE p.oid='app.send(uuid,uuid,text,bigint)'::regprocedure`)

	for _, args := range [][]any{
		{nil, key, "bob", 1}, {cash, key, "bob", 1}, {alice, nil, "bob", 1},
		{alice, cash, "bob", 1}, {alice, "20000000-0000-1000-8000-000000000001", "bob", 1},
		{alice, key, nil, 1}, {alice, key, "BOB", 1}, {alice, key, "bo", 1},
		{alice, key, "abcdefghijklmnopqrstu", 1}, {alice, key, "bob ", 1},
		{alice, key, "bob", nil}, {alice, key, "bob", 0}, {alice, key, "bob", -1}, {alice, key, "bob", 1000001},
	} {
		requireRejection(t, f.app, args...)
	}
	requireClean(t, f.observer, nil)
}

// A business denial, a missing function, a grant failure, or an incidental
// table constraint is not explicit validation at the function boundary.
func requireRejection(t *testing.T, c *pgx.Conn, args ...any) {
	t.Helper()
	run(t, c, beginSend)
	_, err := c.Exec(t.Context(), transferSQL, args...)
	run(t, c, "ROLLBACK")
	var e *pgconn.PgError
	if !errors.As(err, &e) || e.Code[:2] == "42" || e.Code[:2] == "23" || e.Code[:2] == "55" || e.Code[:2] == "57" {
		t.Fatalf("expected explicit rejection, got %v", err)
	}
}

func testIntegrityFailures(t *testing.T, admin *pgx.Conn) {
	for _, tc := range []struct {
		name, id     string
		removeWallet bool
	}{
		{"sender_seed", alice, false}, {"sender_wallet", alice, true},
		{"recipient_seed", bob, false}, {"recipient_wallet", bob, true},
	} {
		t.Run("DB02_missing_"+tc.name, func(t *testing.T) {
			f := newFixture(t, admin, tc.name)
			owner := connect(t, f.db, "wallet_migrator")
			run(t, owner, "SET ROLE wallet_owner")
			run(t, owner, "DELETE FROM app.decisions WHERE credit=$1", tc.id)
			if tc.removeWallet {
				run(t, owner, "DELETE FROM app.accounts WHERE id=$1", tc.id)
			}
			requireRejection(t, f.app, alice, key, "bob", 1)
			check(t, f.observer, "integrity failure left no new decision", `SELECT
                count(*)=2 AND bool_and(kind='seed') FROM app.decisions`)
		})
	}
}
