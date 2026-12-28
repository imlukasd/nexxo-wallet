// nexxo-fp: c8218092
package money_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	cash   = "00000000-0000-0000-0000-000000000000"
	alice  = "10000000-0000-4000-8000-000000000001"
	bob    = "10000000-0000-4000-8000-000000000002"
	carol  = "10000000-0000-4000-8000-000000000003"
	signup = `INSERT INTO app.users(id,handle,password_phc) VALUES ($1,$2,'fixture')`
)

func connect(t *testing.T, db, role string) *pgx.Conn {
	t.Helper()
	c, err := pgx.Connect(t.Context(), "host=/tmp sslmode=disable dbname="+db+" user="+role)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	return c
}

func run(t *testing.T, c *pgx.Conn, sql string, args ...any) {
	t.Helper()
	if _, err := c.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func check(t *testing.T, c *pgx.Conn, label, sql string, args ...any) {
	t.Helper()
	var ok bool
	if err := c.QueryRow(t.Context(), sql, args...).Scan(&ok); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	if !ok {
		t.Fatalf("%s: expected true, got false", label)
	}
}

func state(t *testing.T, err error, code string) *pgconn.PgError {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != code {
		t.Fatalf("expected SQLSTATE %s, got %v", code, err)
	}
	return pgErr
}

func migrate(t *testing.T, args ...string) {
	t.Helper()
	if out, err := goose(t, "wallet", args...).CombinedOutput(); err != nil {
		t.Fatalf("goose %v: %v: %s", args, err, out)
	}
}

func goose(t *testing.T, db string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(t.Context(), "./goose", append([]string{"-dir", "db", "-table", "migration.goose_db_version"}, args...)...)
	cmd.Env = append(os.Environ(), "GOOSE_DRIVER=postgres",
		"GOOSE_DBSTRING=host=/tmp sslmode=disable dbname="+db+" user=wallet_migrator role=wallet_owner")
	return cmd
}

func TestProvision(t *testing.T) {
	if os.Getenv("MONEY001_ISOLATED_PG") != "1" {
		t.Skip("run sh test/money/postgres.sh")
	}
	admin := connect(t, "postgres", "postgres")
	check(t, admin, "socket-only fixture", `SELECT current_setting('listen_addresses')=''`)
	run(t, admin, `CREATE ROLE wallet_owner NOLOGIN;
        CREATE ROLE wallet_migrator LOGIN NOINHERIT;
        GRANT wallet_owner TO wallet_migrator WITH INHERIT FALSE, SET TRUE;
        CREATE ROLE wallet_app LOGIN;
        CREATE ROLE wallet_agent LOGIN`)
	run(t, admin, "CREATE DATABASE wallet")
	run(t, admin, "GRANT CREATE ON DATABASE wallet TO wallet_owner")
	observer := connect(t, "wallet", "postgres")
	run(t, observer, `REVOKE CREATE ON SCHEMA public FROM PUBLIC;
        CREATE SCHEMA migration AUTHORIZATION wallet_owner`)
	owner := connect(t, "wallet", "wallet_migrator")
	run(t, owner, "SET ROLE wallet_owner")
	app := connect(t, "wallet", "wallet_app")
	check(t, app, "runtime identity", `SELECT session_user='wallet_app' AND current_user='wallet_app'`)

	migrate(t, "up-to", "1")
	check(t, observer, "users only", `SELECT to_regclass('app.users') IS NOT NULL AND to_regclass('app.accounts') IS NULL`)
	migrate(t, "up-to", "2")
	check(t, observer, "P01: app.accounts exists after Goose up-to 2", `SELECT to_regclass('app.accounts') IS NOT NULL`)
	checkStorage(t, observer)
	inventory(t, observer, 0)
	// Exercise Down before adding users. Never downgrade a shared or funded database.
	migrate(t, "down")
	check(t, observer, "P12: only 001 remains", `SELECT to_regclass('app.users') IS NOT NULL
        AND NOT EXISTS (SELECT FROM pg_class WHERE relnamespace='app'::regnamespace
            AND relname IN ('accounts','decisions','journal','postings','receipts'))
        AND to_regprocedure('app.send(uuid,uuid,text,bigint)') IS NULL
        AND NOT EXISTS (SELECT FROM pg_trigger WHERE tgrelid='app.users'::regclass AND NOT tgisinternal)
        AND NOT EXISTS (SELECT FROM migration.goose_db_version WHERE version_id>1)`)
	migrate(t, "up-to", "2")
	inventory(t, observer, 0)
	check(t, observer, "P01: versions 1 and 2 only", `SELECT array_agg(version_id ORDER BY version_id)=ARRAY[1,2]::bigint[]
        FROM migration.goose_db_version WHERE version_id>0 AND is_applied`)

	run(t, app, signup, alice, "alice")
	inventory(t, observer, 1)
	check(t, app, "P02: opening balance", `SELECT
        COALESCE(sum(amount) FILTER (WHERE side='credit'),0)
        - COALESCE(sum(amount) FILTER (WHERE side='debit'),0)=1000000
        FROM app.postings WHERE account_id=$1`, alice)
	run(t, app, signup, bob, "bob")
	inventory(t, observer, 2)

	t.Run("P04_rollback", func(t *testing.T) {
		tx := connect(t, "wallet", "wallet_app")
		run(t, tx, "BEGIN")
		run(t, tx, signup, carol, "carol")
		check(t, tx, "seed visible before rollback", `SELECT count(*)=1 FROM app.postings
            WHERE account_id=$1 AND side='credit' AND amount=1000000`, carol)
		inventory(t, observer, 2)
		run(t, tx, "ROLLBACK")
		inventory(t, observer, 2)
	})
	t.Run("P05_seed_failure", func(t *testing.T) {
		// Reject the last write after the user and wallet inserts have started.
		run(t, owner, `ALTER TABLE app.decisions ADD CONSTRAINT fixture_no_new_seeds CHECK (kind <> 'seed') NOT VALID`)
		defer run(t, owner, "ALTER TABLE app.decisions DROP CONSTRAINT fixture_no_new_seeds")
		_, err := app.Exec(t.Context(), signup, carol, "carol")
		if state(t, err, "23514").ConstraintName != "fixture_no_new_seeds" {
			t.Fatalf("unexpected failure: %v", err)
		}
		inventory(t, observer, 2)
	})
	t.Run("P06_P07_P08_constraints", testConstraints)
	t.Run("P09_views", testViews)
	t.Run("P11_privileges", testPrivileges)
	inventory(t, observer, 2)
	t.Run("P10_duplicate_handle", func(t *testing.T) { testConflict(t, observer) })
	t.Run("DB02_reconciliation_controls", testReconciliation)
	// PostgreSQL requires an idle source database for CREATE DATABASE ... TEMPLATE.
	for _, c := range []*pgx.Conn{app, owner, observer} {
		if err := c.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("BAL_upgrade", func(t *testing.T) { testUpgrade(t, admin) })
	// The writer cases below run on the current schema.
	migrate(t, "up")
	t.Run("BAL_projection", func(t *testing.T) { testProjection(t, admin) })
	t.Run("DB01_send", func(t *testing.T) { testWriter(t, admin) })
}

// Compare the entire committed opening-only fixture, including unexpected extra rows.
func inventory(t *testing.T, c *pgx.Conn, n int) {
	t.Helper()
	check(t, c, "P01-P05: cash, wallet ownership and one valid seed per user", `SELECT
        (SELECT count(*) FROM app.users)=$1 AND (SELECT count(*) FROM app.accounts)=$1+1
        AND (SELECT count(*) FROM app.decisions)=$1
        AND (SELECT count(*) FROM app.accounts WHERE id=$2 AND owner_id IS NULL)=1
        AND NOT EXISTS (SELECT FROM app.users u WHERE
            (SELECT count(*) FROM app.accounts a WHERE a.id=u.id AND a.owner_id=u.id)<>1 OR
            (SELECT count(*) FROM app.decisions d WHERE d.credit=u.id AND d.kind='seed'
                AND d.debit=$2 AND d.outcome='posted' AND d.amount=1000000
                AND d.k IS NULL AND d.target IS NULL)<>1)`, n, cash)
	check(t, c, "P03: cumulative cash debit", `SELECT COALESCE(sum(amount),0)=$1::bigint * 1000000
        FROM app.postings WHERE account_id=$2 AND side='debit'`, n, cash)
	compareViews(t, c)
}

func testConflict(t *testing.T, observer *pgx.Conn) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	a, b := connect(t, "wallet", "wallet_app"), connect(t, "wallet", "wallet_app")
	run(t, a, "BEGIN")
	run(t, a, signup, carol, "carol")
	done := make(chan error, 1)
	go func() {
		_, err := b.Exec(ctx, `INSERT INTO app.users(handle,password_phc) VALUES ('carol','fixture')`)
		done <- err
		close(done)
	}()
	// Join the blocked query before the test closes its connection, even on failure.
	defer func() { cancel(); <-done }()
	for {
		var waiting bool
		if err := observer.QueryRow(ctx, `SELECT $1::int=ANY(pg_blocking_pids($2))`,
			int(a.PgConn().PID()), int(b.PgConn().PID())).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("second signup completed without waiting: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	run(t, a, "COMMIT")
	state(t, <-done, "23505")
	check(t, observer, "committed contender", `SELECT count(*)=1 AND bool_and(id=$1) FROM app.users WHERE handle='carol'`, carol)
	inventory(t, observer, 3)
}
