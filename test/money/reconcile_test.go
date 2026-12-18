// nexxo-fp: aee47571
package money_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Expected sends come from test inputs and the returned decision IDs, never
// from a query against the ledger. An empty credit represents SQL NULL.
type expectedSend struct {
	ID, Actor, Key, Target, Credit, Outcome string
	Amount                                  int64
}

// One statement gives all checks the same snapshot. Derive movements from
// raw decisions independently of the journal and posting projections.
const reconciliation = `
WITH expected AS (
    SELECT "ID","Actor","Key","Target",NULLIF("Credit",'')::uuid,"Outcome","Amount"
    FROM jsonb_to_recordset($1::jsonb) AS x("ID" uuid,"Actor" uuid,"Key" uuid,
        "Target" text,"Credit" text,"Outcome" text,"Amount" bigint)
), actual AS (
    SELECT id,debit,k,target,credit,outcome,amount FROM app.decisions WHERE kind='send'
), wallets AS (
    SELECT id,owner_id FROM app.accounts WHERE id <> $2::uuid
), legs AS (
    SELECT d.id,d.seq,p.account,p.side,d.amount
    FROM app.decisions d CROSS JOIN LATERAL
        (VALUES (d.debit,'debit'),(d.credit,'credit')) AS p(account,side)
    WHERE d.outcome='posted'
), movements AS (
    SELECT account,seq,CASE side WHEN 'credit' THEN amount ELSE -amount END AS delta
    FROM legs WHERE account <> $2
), running AS (
    SELECT SUM(delta) OVER (PARTITION BY account ORDER BY seq ROWS UNBOUNDED PRECEDING) AS balance
    FROM movements
), totals AS (
    SELECT (SELECT count(*)::numeric*1000000 FROM app.users) AS issued,
           COALESCE((SELECT sum(amount) FROM legs WHERE account=$2 AND side='debit'),0) AS cash,
           COALESCE((SELECT sum(delta) FROM movements),0) AS liability
)
SELECT ARRAY(
    SELECT 'ownership' WHERE EXISTS (
        SELECT FROM app.users u FULL JOIN wallets w ON w.id=u.id
        WHERE u.id IS NULL OR w.id IS NULL OR w.owner_id IS DISTINCT FROM u.id)
    UNION ALL SELECT 'cash' WHERE (SELECT count(*) FROM app.accounts WHERE id=$2 AND owner_id IS NULL)<>1
    UNION ALL SELECT 'seed' WHERE EXISTS (
        SELECT FROM wallets w LEFT JOIN app.decisions d ON d.credit=w.id AND d.kind='seed'
        GROUP BY w.id HAVING count(d.id)<>1 OR NOT bool_and(d.debit=$2 AND d.amount=1000000
            AND d.outcome='posted' AND d.k IS NULL AND d.target IS NULL))
    UNION ALL SELECT 'postings' WHERE EXISTS (
        (SELECT id,account,side,amount FROM legs EXCEPT ALL SELECT * FROM app.postings)
        UNION ALL (SELECT * FROM app.postings EXCEPT ALL SELECT id,account,side,amount FROM legs))
    UNION ALL SELECT 'denied' WHERE EXISTS (
        SELECT FROM app.postings p JOIN app.decisions d ON p.entry_id=d.id WHERE d.outcome<>'posted')
    UNION ALL SELECT 'recipient' WHERE EXISTS (
        SELECT FROM actual a LEFT JOIN app.users u ON u.handle=a.target
        WHERE a.outcome='posted' AND (u.id IS NULL OR a.credit IS DISTINCT FROM u.id))
    UNION ALL SELECT 'key' WHERE EXISTS (SELECT FROM actual GROUP BY debit,k HAVING count(*)<>1)
    UNION ALL SELECT 'intent' WHERE EXISTS (
        (TABLE expected EXCEPT ALL TABLE actual) UNION ALL (TABLE actual EXCEPT ALL TABLE expected))
    UNION ALL SELECT 'overdraft' WHERE EXISTS (SELECT FROM running WHERE balance<0)
    UNION ALL SELECT 'conservation' FROM totals WHERE issued<>cash OR issued<>liability
)`

func violations(t *testing.T, c *pgx.Conn, want []expectedSend) []string {
	t.Helper()
	if want == nil {
		want = []expectedSend{}
	}
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	if err := c.QueryRow(t.Context(), reconciliation, data, cash).Scan(&found); err != nil {
		t.Fatal(err)
	}
	return found
}

func requireClean(t *testing.T, c *pgx.Conn, want []expectedSend) {
	t.Helper()
	if found := violations(t, c, want); len(found) > 0 {
		t.Fatalf("unexpected ledger violations: %v", found)
	}
	compareViews(t, c)
}

// Challenge the checker even before the send writer exists. Changes are
// private to one owner transaction on the disposable cluster.
func testReconciliation(t *testing.T) {
	c := ownerFixture(t)
	defer run(t, c, "ROLLBACK")
	requireClean(t, c, nil)
	const id = "30000000-0000-4000-8000-000000000001"
	run(t, c, `INSERT INTO app.decisions(id,kind,debit,credit,k,target,amount,outcome)
        VALUES ($1,'send',$2,$3,$4,'bob',120000,'posted')`, id, alice, bob, key)
	want := []expectedSend{{id, alice, key, "bob", bob, "posted", 120000}}
	requireClean(t, c, want)

	const view = `ALTER VIEW app.postings RENAME TO original_postings;
        CREATE VIEW app.postings AS SELECT * FROM app.original_postings `
	for _, tc := range []struct {
		name, fault string
		detect      []string
	}{
		{"missing_seed", `DELETE FROM app.decisions WHERE kind='seed' AND credit='` + carol + `'::uuid`, []string{"seed", "conservation"}},
		{"missing_wallet", `DELETE FROM app.decisions WHERE credit='` + carol + `'::uuid;
            DELETE FROM app.accounts WHERE id='` + carol + `'::uuid`, []string{"ownership"}},
		{"missing_postings", view + `WHERE false`, []string{"postings"}},
		{"extra_postings", view + `UNION ALL SELECT * FROM app.original_postings`, []string{"postings"}},
		{"wrong_amount", `ALTER VIEW app.postings RENAME TO original_postings;
            CREATE VIEW app.postings AS SELECT entry_id,account_id,side,amount+1 AS amount FROM app.original_postings`, []string{"postings"}},
		{"wrong_account", `ALTER VIEW app.postings RENAME TO original_postings;
            CREATE VIEW app.postings AS SELECT entry_id,'` + carol + `'::uuid AS account_id,side,amount FROM app.original_postings`, []string{"postings"}},
		{"wrong_recipient", `UPDATE app.decisions SET credit='` + carol + `'::uuid WHERE kind='send'`, []string{"recipient", "intent"}},
		{"wrong_intent", `UPDATE app.decisions SET target='carol',credit='` + carol + `'::uuid WHERE kind='send'`, []string{"intent"}},
		{"wrong_id", `UPDATE app.decisions SET id=gen_random_uuid() WHERE kind='send'`, []string{"intent"}},
		{"duplicate_key", `DROP INDEX app.decisions_send_key;
            INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome)
            SELECT kind,debit,credit,k,target,amount,outcome FROM app.decisions WHERE kind='send'`, []string{"key"}},
		// Alice spends 120k then 900k, then receives 900k. Final balances look healthy.
		{"temporary_overdraft", `INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome)
            SELECT 'send',debit,credit,gen_random_uuid(),'bob',900000,'posted' FROM app.decisions WHERE kind='send';
            INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome)
            SELECT 'send',credit,debit,gen_random_uuid(),'alice',900000,'posted' FROM app.decisions WHERE amount=900000`, []string{"overdraft"}},
		{"denial_posted", `UPDATE app.decisions SET outcome='insufficient_funds' WHERE kind='send'; ` + view +
			`UNION ALL SELECT id,debit,'debit',amount FROM app.decisions WHERE kind='send'`, []string{"denied", "postings"}},
		{"cash_missing", `DELETE FROM app.decisions; DELETE FROM app.accounts WHERE owner_id IS NULL`, []string{"cash", "conservation"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run(t, c, "SAVEPOINT fault")
			defer run(t, c, "ROLLBACK TO fault; RELEASE fault")
			run(t, c, tc.fault)
			found := violations(t, c, want)
			for _, name := range tc.detect {
				if !slices.Contains(found, name) {
					t.Errorf("missed %s, observed %v", name, found)
				}
			}
		})
	}
	requireClean(t, c, want)
}
