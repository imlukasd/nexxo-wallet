// nexxo-fp: eb0b1ce5
package money_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Recompute every balance from raw decisions, not through a view or the trigger.
const drifted = `SELECT count(*) FROM app.accounts a WHERE a.owner_id IS NOT NULL AND a.balance IS DISTINCT FROM
    (SELECT COALESCE(sum(CASE WHEN d.credit=a.id THEN d.amount ELSE -d.amount END),0)
     FROM app.decisions d WHERE d.outcome='posted' AND a.id IN (d.debit,d.credit))`

func drift(t *testing.T, c *pgx.Conn, want int) {
	t.Helper()
	check(t, c, "stored balances that differ from the ledger", `SELECT (`+drifted+`)=$1`, want)
}

// waitBlocked returns once the blocker holds back a session of this database.
func waitBlocked(t *testing.T, observer *pgx.Conn, blocker *pgx.Conn, done <-chan error) {
	t.Helper()
	for range 500 {
		var waiting bool
		if err := observer.QueryRow(t.Context(), `SELECT EXISTS (SELECT FROM pg_stat_activity
            WHERE $1::int=ANY(pg_blocking_pids(pid)))`, int(blocker.PgConn().PID())).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("finished without waiting: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatal("no session waited")
}

// Upgrade a used ledger at version 2 while one transfer is still uncommitted.
func testUpgrade(t *testing.T, admin *pgx.Conn) {
	run(t, admin, "CREATE DATABASE upgrade TEMPLATE wallet")
	app, observer := connect(t, "upgrade", "wallet_app"), connect(t, "upgrade", "postgres")
	first := commitSend(t, app, expectedSend{"", alice, key, "bob", bob, "posted", 600000})
	denied := commitSend(t, app, expectedSend{"", alice, k2, "carol", carol, "insufficient_funds", 600000})
	late := decide(t, app, expectedSend{"", bob, k3, "carol", carol, "posted", 50000})

	cmd := goose(t, "upgrade", "up")
	done := make(chan error, 1)
	go func() {
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Logf("goose: %s", out)
		}
		done <- err
	}()
	waitBlocked(t, observer, app, done)
	run(t, app, "COMMIT")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	f := fixture{"upgrade", app, observer}
	observe(t, f, []expectedSend{first, denied, late}, 400000, 1550000, 1050000)
	drift(t, observer, 0)
	check(t, observer, "cash keeps no stored balance", `SELECT balance IS NULL FROM app.accounts WHERE id=$1`, cash)

	// Decisions from before the upgrade replay, and new ones continue from there.
	commitSend(t, app, first)
	commitSend(t, app, denied)
	next := commitSend(t, app, expectedSend{"", alice, "20000000-0000-4000-8000-000000000004", "carol", carol, "posted", 400000})
	observe(t, f, []expectedSend{first, denied, late, next}, 0, 1550000, 1450000)
	drift(t, observer, 0)
}

func testProjection(t *testing.T, admin *pgx.Conn) {
	f := newFixture(t, admin, "projection")
	check(t, f.app, "runtime reads balances and writes none", `SELECT has_table_privilege('app.wallets','SELECT')
        AND NOT has_table_privilege('app.wallets','INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER')
        AND NOT has_any_column_privilege('app.wallets','INSERT,UPDATE')
        AND NOT has_any_column_privilege('app.accounts','SELECT,INSERT,UPDATE')
        AND NOT has_function_privilege('app.apply_posting()','EXECUTE')`)
	check(t, f.app, "wallets only, never demo cash", `SELECT count(*)=3 AND bool_and(balance=1000000) FROM app.wallets`)
	// The view adds up row and shards, so nobody can write through it. The
	// missing privilege is checked above.
	_, err := f.app.Exec(t.Context(), "UPDATE app.wallets SET balance=balance+1")
	state(t, err, "0A000")
	_, err = f.app.Exec(t.Context(), "UPDATE app.wallets SET id=id")
	state(t, err, "42501")

	owner := connect(t, f.db, "wallet_migrator")
	run(t, owner, "SET ROLE wallet_owner")
	// The table refuses an overdraft even from its owner, outside app.send.
	_, err = owner.Exec(t.Context(), send, alice, bob, key, "bob", "posted")
	if err != nil {
		t.Fatal(err)
	}
	_, err = owner.Exec(t.Context(), `INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome)
        VALUES ('send',$1,$2,$3,'bob',880001,'posted')`, alice, bob, k2)
	if state(t, err, "23514").ConstraintName != "accounts_balance" {
		t.Fatalf("unexpected constraint: %v", err)
	}
	drift(t, f.observer, 0)

	t.Run("signups_do_not_wait_for_each_other", func(t *testing.T) {
		second := connect(t, f.db, "wallet_app")
		run(t, second, "SET lock_timeout='1s'")
		run(t, f.app, "BEGIN")
		run(t, f.app, signup, "10000000-0000-4000-8000-000000000004", "dung")
		run(t, second, signup, "10000000-0000-4000-8000-000000000005", "erin")
		run(t, f.app, "COMMIT")
		check(t, f.app, "both openings", `SELECT count(*)=5 AND sum(balance)=5000000 FROM app.wallets`)
		drift(t, f.observer, 0)
	})
	t.Run("control_detects_drift", func(t *testing.T) {
		run(t, owner, "UPDATE app.accounts SET balance=balance+1 WHERE id=$1", carol)
		drift(t, f.observer, 1)
	})
}
