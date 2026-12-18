// nexxo-fp: ce1da761
package money_test

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

// Owner-only controls never commit. The runtime gets no fixture privileges.
func ownerFixture(t *testing.T) *pgx.Conn {
	t.Helper()
	c := connect(t, "wallet", "wallet_migrator")
	run(t, c, "BEGIN")
	run(t, c, "SET LOCAL ROLE wallet_owner")
	// Closing the connection at test cleanup also rolls back any open transaction.
	return c
}

func reject(t *testing.T, c *pgx.Conn, code, sql string, args ...any) {
	t.Helper()
	run(t, c, "SAVEPOINT invalid")
	_, err := c.Exec(t.Context(), sql, args...)
	state(t, err, code)
	run(t, c, "ROLLBACK TO invalid; RELEASE invalid")
}

const send = `INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome)
    VALUES ('send',$1,$2,$3,$4,120000,$5)`
const key = "20000000-0000-4000-8000-000000000001"

func checkStorage(t *testing.T, c *pgx.Conn) {
	t.Helper()
	check(t, c, "P01: wallet identity without a stored balance", `SELECT count(*)=2
        AND bool_and(attname IN ('id','owner_id') AND atttypid='uuid'::regtype)
        FROM pg_attribute WHERE attrelid='app.accounts'::regclass AND attnum>0 AND NOT attisdropped`)
	check(t, c, "P01: exact amount, generated sequence and display time", `SELECT
        count(*) FILTER (WHERE attname='amount' AND atttypid='bigint'::regtype)=1
        AND count(*) FILTER (WHERE attname='seq' AND atttypid='bigint'::regtype AND attidentity='a')=1
        AND count(*) FILTER (WHERE attname='recorded_at' AND atttypid='timestamptz'::regtype)=1
        FROM pg_attribute WHERE attrelid='app.decisions'::regclass AND attnum>0 AND NOT attisdropped`)
	check(t, c, "P01: per-insert sequence allocation", `SELECT seqcache=1 FROM pg_sequence
        WHERE seqrelid=pg_get_serial_sequence('app.decisions','seq')::regclass`)
	check(t, c, "P01: durable identifiers", `SELECT count(*)=2 FROM pg_constraint k
        JOIN pg_attribute a ON a.attrelid=k.conrelid AND k.conkey=ARRAY[a.attnum]
        WHERE k.contype='p' AND a.attname='id'
        AND k.conrelid IN ('app.accounts'::regclass,'app.decisions'::regclass)`)
}

func testConstraints(t *testing.T) {
	c := ownerFixture(t)
	reject(t, c, "23505", `INSERT INTO app.decisions(kind,debit,credit,amount,outcome)
        VALUES ('seed',$1,$2,1000000,'posted')`, cash, alice)
	// Use existing rows so neither a duplicate seed nor a missing FK can mask a bad CHECK.
	for _, change := range []string{
		"amount=999999", "amount=0", "amount=-1", "credit=NULL", "credit=debit", "debit=credit",
		"k=gen_random_uuid()", "target='bob'", "outcome='insufficient_funds'", "kind='unknown'",
	} {
		t.Run("seed_"+change, func(t *testing.T) {
			reject(t, c, "23514", "UPDATE app.decisions SET "+change+" WHERE credit=$1", alice)
		})
	}
	for _, column := range []string{"id", "kind", "debit", "amount", "outcome", "recorded_at"} {
		reject(t, c, "23502", "UPDATE app.decisions SET "+column+"=NULL WHERE credit=$1", alice)
	}
	run(t, c, send, alice, bob, key, "bob", "posted")
	reject(t, c, "23505", send, alice, bob, key, "bob", "posted")
	run(t, c, send, bob, alice, key, "alice", "posted")
	for _, change := range []string{
		"amount=0", "amount=-1", "amount=1000001", "credit=NULL", "credit=debit",
		"debit='" + cash + "'", "credit='" + cash + "'", "k=NULL", "target=NULL", "target='Bob'",
		"outcome='unknown'", "outcome='self_transfer'", "outcome='recipient_not_found'",
		"credit=NULL,outcome='insufficient_funds'",
	} {
		t.Run("send_"+change, func(t *testing.T) {
			reject(t, c, "23514", "UPDATE app.decisions SET "+change+" WHERE debit=$1 AND k=$2", alice, key)
		})
	}
	run(t, c, "UPDATE app.decisions SET amount=1 WHERE debit=$1", alice)
	run(t, c, "UPDATE app.decisions SET amount=1000000 WHERE debit=$1", bob)
	reject(t, c, "23503", `UPDATE app.decisions SET credit=$1 WHERE k=$2 AND debit=$3`, carol, key, alice)
	reject(t, c, "23503", `UPDATE app.decisions SET debit=$1 WHERE k=$2 AND debit=$3`, carol, key, alice)
	run(t, c, "DELETE FROM app.decisions; DELETE FROM app.accounts")
	const account = `INSERT INTO app.accounts(id,owner_id) VALUES ($1,$2)`
	reject(t, c, "23514", account, cash, alice)
	reject(t, c, "23514", account, alice, nil)
	reject(t, c, "23514", account, alice, bob)
	reject(t, c, "23503", account, carol, carol)
	run(t, c, account, alice, alice)
	reject(t, c, "23505", account, alice, alice)
}

func testViews(t *testing.T) {
	c := ownerFixture(t)
	run(t, c, send, alice, bob, key, "bob", "posted")
	run(t, c, send, bob, alice, key, "alice", "insufficient_funds")
	run(t, c, send, alice, nil, "20000000-0000-4000-8000-000000000002", "unknown", "recipient_not_found")
	run(t, c, send, alice, nil, "20000000-0000-4000-8000-000000000003", "alice", "self_transfer")
	check(t, c, "two openings and one posted send", `SELECT (SELECT count(*) FROM app.journal)=3
        AND (SELECT count(*) FROM app.postings)=6 AND (SELECT count(*) FROM app.receipts)=4`)
	compareViews(t, c)
}

// Compare multisets in both directions. Equal totals can hide wrong IDs or duplicate legs.
func compareViews(t *testing.T, c *pgx.Conn) {
	t.Helper()
	for _, pair := range []struct{ label, expected, observed string }{
		{"journal", `SELECT id,debit,credit,amount FROM app.decisions WHERE outcome='posted'`,
			`SELECT id,debit,credit,amount FROM app.journal`},
		{"postings", `SELECT d.id,leg.account_id,leg.side,d.amount FROM app.decisions d
            CROSS JOIN LATERAL (VALUES (d.debit,'debit'),(d.credit,'credit')) leg(account_id,side)
            WHERE d.outcome='posted'`, `SELECT entry_id,account_id,side,amount FROM app.postings`},
		{"receipts", `SELECT debit,k,id,target,amount,outcome FROM app.decisions WHERE kind='send'`,
			`SELECT debit,k,id,target,amount,outcome FROM app.receipts`},
	} {
		check(t, c, "P13: exact "+pair.label, `WITH expected AS (`+pair.expected+`), observed AS (`+pair.observed+`)
            SELECT NOT EXISTS ((TABLE expected EXCEPT ALL TABLE observed)
                UNION ALL (TABLE observed EXCEPT ALL TABLE expected))`)
	}
}

func testPrivileges(t *testing.T) {
	app := connect(t, "wallet", "wallet_app")
	check(t, app, "no owner or persistent schema creation", `SELECT NOT pg_has_role(current_user,'wallet_owner','MEMBER')
        AND NOT has_schema_privilege('app','CREATE') AND NOT has_schema_privilege('public','CREATE')`)
	check(t, app, "restricted AFTER INSERT provisioning trigger", `SELECT count(*)=1 AND bool_and(
        p.prosecdef AND p.proowner='wallet_owner'::regrole AND NOT has_function_privilege(p.oid,'EXECUTE')
        AND COALESCE('search_path=pg_catalog, pg_temp'=ANY(p.proconfig),false))
        FROM pg_trigger g JOIN pg_proc p ON p.oid=g.tgfoid
        WHERE g.tgrelid='app.users'::regclass AND NOT g.tgisinternal AND g.tgtype=5`)
	check(t, app, "no sequence access", `SELECT NOT EXISTS (SELECT FROM pg_class
        WHERE CASE WHEN relnamespace='app'::regnamespace AND relkind='S'
            THEN has_sequence_privilege(oid,'USAGE,SELECT,UPDATE') ELSE false END)`)
	for _, table := range []string{"accounts", "decisions", "journal", "postings", "receipts"} {
		view := table != "accounts" && table != "decisions"
		check(t, app, table+" read and write boundary", `SELECT relowner='wallet_owner'::regrole
            AND has_table_privilege(oid,'SELECT')=$2
            AND NOT has_table_privilege(oid,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER')
            AND NOT has_any_column_privilege(oid,'INSERT,UPDATE,REFERENCES')
            AND has_any_column_privilege(oid,'SELECT')=$2
            FROM pg_class WHERE oid=$1::regclass`, "app."+table, view)
		if view {
			run(t, app, "SELECT * FROM app."+table+" LIMIT 1")
			var writable bool
			if err := app.QueryRow(t.Context(), `SELECT pg_column_is_updatable(attrelid,attnum,true)
                FROM pg_attribute WHERE attrelid=$1::regclass AND attname='amount'`, "app."+table).Scan(&writable); err != nil {
				t.Fatal(err)
			}
			// UNION ALL views may reject updates structurally. Inspect their grants above.
			if writable {
				deniedWrite(t, app, "UPDATE app."+table+" SET amount=amount")
			}
		}
	}
	// Prove each statement is valid as the owner, then check the runtime SQLSTATE.
	for _, sql := range []string{
		`INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome)
            VALUES ('send','` + alice + `','` + bob + `',gen_random_uuid(),'bob',1,'posted')`,
		"UPDATE app.decisions SET amount=amount",
		"UPDATE app.accounts SET owner_id=owner_id",
		"DELETE FROM app.decisions",
		"DELETE FROM app.accounts WHERE false",
		"INSERT INTO app.accounts(id,owner_id) SELECT NULL::uuid,NULL::uuid WHERE false",
		"TRUNCATE app.decisions,app.accounts",
	} {
		deniedWrite(t, app, sql)
	}
}

func deniedWrite(t *testing.T, app *pgx.Conn, sql string) {
	t.Helper()
	t.Logf("runtime must reject %s", sql)
	c := ownerFixture(t)
	run(t, c, sql)
	run(t, c, "ROLLBACK")
	_, err := app.Exec(t.Context(), sql)
	state(t, err, "42501")
}
