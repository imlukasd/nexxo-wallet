// nexxo-fp: 9978a782
package db001_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const alice = "7b31d312-67a4-45c2-a1af-569de723f910"
const zero = "00000000-0000-0000-0000-000000000000"

// Only the disposable cluster in postgres.sh accepts these local socket connections.
func connect(t *testing.T, db, role string) *pgx.Conn {
	t.Helper()
	c, err := pgx.Connect(t.Context(), "host=/tmp sslmode=disable dbname="+db+" user="+role)
	if err != nil {
		t.Fatalf("connect as %s: %v", role, err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	return c
}

func run(t *testing.T, c *pgx.Conn, sql string, args ...any) {
	t.Helper()
	if _, err := c.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func require(t *testing.T, c *pgx.Conn, label, query string, args ...any) {
	t.Helper()
	var ok bool
	if err := c.QueryRow(t.Context(), query, args...).Scan(&ok); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	if !ok {
		t.Fatalf("%s: expected true, got false", label)
	}
}

func state(t *testing.T, err error, want string) string {
	t.Helper()
	var e *pgconn.PgError
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("expected SQLSTATE %s, got %v", want, err)
	}
	return e.ConstraintName
}

// The migration login must assume the non-login owner on every Goose connection.
func goose(t *testing.T, db, dir string, args ...string) ([]byte, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "./goose", append([]string{"-dir", dir, "-table", "migration.goose_db_version"}, args...)...)
	cmd.Env = append(os.Environ(), "GOOSE_DRIVER=postgres",
		"GOOSE_DBSTRING=host=/tmp sslmode=disable dbname="+db+" user=wallet_migrator role=wallet_owner")
	return cmd.CombinedOutput()
}

func freshDB(t *testing.T, admin *pgx.Conn, db string) *pgx.Conn {
	t.Helper()
	name := pgx.Identifier{db}.Sanitize()
	run(t, admin, "CREATE DATABASE "+name)
	run(t, admin, "GRANT CREATE ON DATABASE "+name+" TO wallet_owner")
	observer := connect(t, db, "postgres")
	run(t, observer, `REVOKE CREATE ON SCHEMA public FROM PUBLIC;
        CREATE SCHEMA migration AUTHORIZATION wallet_owner`)
	if out, err := goose(t, db, "db", "version"); err != nil {
		t.Fatalf("Goose metadata setup: %v: %s", err, out)
	}
	require(t, observer, "Goose history owned by wallet_owner",
		`SELECT relowner = 'wallet_owner'::regrole FROM pg_class WHERE oid = 'migration.goose_db_version'::regclass`)
	return observer
}

func TestUsers(t *testing.T) {
	if os.Getenv("DB001_ISOLATED_PG") != "1" {
		t.Skip("run sh scripts/db001/postgres.sh")
	}
	admin := connect(t, "postgres", "postgres")
	require(t, admin, "socket-only server", "SELECT current_setting('listen_addresses') = ''")
	run(t, admin, `CREATE ROLE wallet_owner NOLOGIN;
        CREATE ROLE wallet_migrator LOGIN NOINHERIT;
        GRANT wallet_owner TO wallet_migrator WITH INHERIT FALSE, SET TRUE;
        CREATE ROLE wallet_app LOGIN`)
	observer := freshDB(t, admin, "wallet")
	app := connect(t, "wallet", "wallet_app")
	require(t, app, "independent runtime login", `SELECT session_user = 'wallet_app' AND current_user = 'wallet_app'`)
	require(t, observer, "empty application schema", `SELECT to_regnamespace('app') IS NULL`)

	for attempt := 1; attempt <= 2; attempt++ {
		out, err := goose(t, "wallet", "db", "up-to", "1")
		if err != nil {
			t.Errorf("MIG-01: Goose up-to 1 (attempt %d): %v: %s", attempt, err, out)
		}
		require(t, observer, "MIG-01: app.users exists after Goose up-to 1", `SELECT to_regclass('app.users') IS NOT NULL`)
		require(t, observer, "MIG-04: only 001 applied once", `SELECT count(*)=1 AND bool_and(version_id=1 AND is_applied)
            FROM migration.goose_db_version WHERE version_id<>0`)
	}
	t.Run("schema", func(t *testing.T) {
		require(t, observer, "MIG-02: exact required columns", `SELECT count(*)=3 AND bool_and(attnotnull AND
            ((attname='id' AND atttypid='uuid'::regtype) OR (attname IN ('handle','password_phc') AND atttypid='text'::regtype)))
            FROM pg_attribute WHERE attrelid='app.users'::regclass AND attnum>0 AND NOT attisdropped`)
		require(t, observer, "primary key on id", `SELECT EXISTS (SELECT FROM pg_constraint k JOIN pg_attribute a
            ON a.attrelid=k.conrelid AND k.conkey=ARRAY[a.attnum]
            WHERE k.conrelid='app.users'::regclass AND k.contype='p' AND a.attname='id')`)
		require(t, observer, "MIG-03: owner of schema and table", `SELECT c.relowner=r.oid AND n.nspowner=r.oid AND NOT r.rolcanlogin AND NOT r.rolsuper
            FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace CROSS JOIN pg_roles r
            WHERE c.oid='app.users'::regclass AND r.rolname='wallet_owner'`)
	})
	t.Run("integrity", func(t *testing.T) { testRows(t, app, observer) })
	t.Run("privileges", func(t *testing.T) { testPrivileges(t, app, observer) })
	for _, finish := range []string{"COMMIT", "ROLLBACK"} {
		t.Run("concurrent_"+finish, func(t *testing.T) { testConflict(t, observer, finish) })
	}
	t.Run("migration_rollback", func(t *testing.T) {
		other := freshDB(t, admin, "fault")
		// Force a failure at the end of Up in a private copy of the actual migration.
		src, err := os.ReadFile("db/001_users.sql")
		if err != nil {
			t.Fatal(err)
		}
		up, _, _ := bytes.Cut(src, []byte("-- +goose Down"))
		dir := t.TempDir()
		if err := os.WriteFile(dir+"/001_users.sql", append(up, []byte("\nSELECT 1/0;\n")...), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := goose(t, "fault", dir, "up-to", "1")
		if err == nil || !bytes.Contains(out, []byte("22012")) {
			t.Fatalf("expected division by zero (22012), got %v: %s", err, out)
		}
		require(t, other, "MIG-05: schema and migration version rolled back", `SELECT to_regnamespace('app') IS NULL
            AND NOT EXISTS (SELECT FROM migration.goose_db_version WHERE version_id<>0)`)
	})
}

func testRows(t *testing.T, app, observer *pgx.Conn) {
	const insert = "INSERT INTO app.users(id,handle,password_phc) VALUES ($1,$2,$3)"
	const auto = "INSERT INTO app.users(handle,password_phc) VALUES ($1,'fixture')"
	run(t, app, insert, alice, "alice", "fixture")
	require(t, app, "read Alice", `SELECT handle='alice' AND password_phc='fixture' FROM app.users WHERE id=$1`, alice)
	for _, h := range []string{"a_1", strings.Repeat("a", 20)} {
		require(t, app, "generated ID", auto+" RETURNING id <> $2::uuid AND uuid_extract_version(id)=4", h, zero)
	}
	var names []string
	for _, tc := range []struct {
		id, handle, phc any
		code            string
	}{
		{alice, "alice_2", "fixture", "23505"},
		{"22222222-2222-4222-8222-222222222222", "alice", "fixture", "23505"},
		{zero, "reserved", "fixture", "23514"},
		{nil, "missing", "fixture", "23502"},
		{"33333333-3333-4333-8333-333333333333", nil, "fixture", "23502"},
		{"44444444-4444-4444-8444-444444444444", "missing", nil, "23502"},
	} {
		_, err := app.Exec(t.Context(), insert, tc.id, tc.handle, tc.phc)
		name := state(t, err, tc.code)
		if tc.code == "23505" {
			names = append(names, name)
		}
	}
	if names[0] == "" || names[1] == "" || names[0] == names[1] {
		t.Fatal("ID and handle conflicts must be distinguishable")
	}
	for _, h := range []string{"", "al", strings.Repeat("a", 21), "Alice", "alice ", " alice", "alice\n", "álìce", "ali-ce"} {
		t.Run("reject_"+h, func(t *testing.T) {
			_, err := app.Exec(t.Context(), auto, h)
			state(t, err, "23514")
		})
	}
	run(t, app, "BEGIN")
	run(t, app, auto, "rollback")
	run(t, app, "ROLLBACK")
	require(t, observer, "only committed users", `SELECT array_agg(handle ORDER BY handle COLLATE "C")=ARRAY['a_1',repeat('a',20),'alice'] FROM app.users`)
}

func testPrivileges(t *testing.T, app, observer *pgx.Conn) {
	require(t, observer, "runtime has no privileged role or membership", `SELECT NOT (rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
        AND NOT EXISTS (SELECT FROM pg_auth_members WHERE member=r.oid)
        FROM pg_roles r WHERE rolname='wallet_app'`)
	require(t, app, "runtime grants including PUBLIC", `SELECT has_schema_privilege('app','USAGE')
        AND NOT has_schema_privilege('app','CREATE') AND NOT has_schema_privilege('public','CREATE')
        AND NOT has_database_privilege(current_database(),'CREATE')
        AND has_table_privilege('app.users','SELECT') AND has_table_privilege('app.users','INSERT')
        AND NOT has_table_privilege('app.users','UPDATE,DELETE,TRUNCATE,TRIGGER,REFERENCES,MAINTAIN')
        AND NOT has_any_column_privilege('app.users','UPDATE,REFERENCES')`)
	require(t, observer, "Goose history protected", `SELECT NOT has_schema_privilege('wallet_app','migration','CREATE')
        AND NOT has_table_privilege('wallet_app','migration.goose_db_version','INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER')
        AND NOT has_any_column_privilege('wallet_app','migration.goose_db_version','INSERT,UPDATE')`)
	run(t, app, "INSERT INTO app.users(handle,password_phc) VALUES ('control','fixture')")
	run(t, observer, "SET ROLE wallet_owner")
	for _, sql := range []string{
		"UPDATE app.users SET handle='control_2' WHERE handle='control'",
		"UPDATE app.users SET password_phc='changed' WHERE handle='control'",
		"DELETE FROM app.users WHERE handle='control'",
		"TRUNCATE app.users",
		"CREATE TABLE app.extra(id int)",
		"ALTER TABLE app.users ADD COLUMN extra text",
		"DROP TABLE app.users",
		"DELETE FROM migration.goose_db_version",
	} {
		t.Log(sql)
		// Same legal statement, same database, different login. Undo even unexpected success.
		run(t, observer, "BEGIN")
		run(t, observer, sql)
		run(t, observer, "ROLLBACK")
		run(t, app, "BEGIN")
		_, err := app.Exec(t.Context(), sql)
		run(t, app, "ROLLBACK")
		state(t, err, "42501")
	}
	run(t, observer, "RESET ROLE")
	for _, role := range []string{"wallet_owner", "wallet_migrator"} {
		_, err := app.Exec(t.Context(), "SET ROLE "+role)
		state(t, err, "42501")
	}
	require(t, observer, "control row unchanged", `SELECT count(*)=1 FROM app.users WHERE handle='control' AND password_phc='fixture'`)
}

func testConflict(t *testing.T, observer *pgx.Conn, finish string) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a, b := connect(t, "wallet", "wallet_app"), connect(t, "wallet", "wallet_app")
	handle := "same_" + strings.ToLower(finish)
	const insert = "INSERT INTO app.users(handle,password_phc) VALUES ($1,'fixture') RETURNING id::text"
	run(t, a, "BEGIN")
	var first, second string
	if err := a.QueryRow(ctx, insert, handle).Scan(&first); err != nil {
		t.Fatal(err)
	}
	aPID, bPID := int(a.PgConn().PID()), int(b.PgConn().PID())
	done := make(chan error, 1)
	go func() { done <- b.QueryRow(ctx, insert, handle).Scan(&second) }()
	// Observe an actual wait on A. A scheduling delay alone cannot prove contention.
	for {
		var blocked bool
		err := observer.QueryRow(ctx, "SELECT $1::int = ANY(pg_blocking_pids($2))", aPID, bPID).Scan(&blocked)
		if err != nil {
			t.Fatalf("waiting for overlap: %v", err)
		}
		if blocked {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("second insert finished before release: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	run(t, a, finish)
	err := <-done
	winner := first
	if finish == "COMMIT" {
		state(t, err, "23505")
	} else {
		if err != nil {
			t.Fatal(err)
		}
		winner = second
	}
	require(t, observer, "single committed winner", `SELECT count(*)=1 AND bool_and(id::text=$2) FROM app.users WHERE handle=$1`, handle, winner)
}
