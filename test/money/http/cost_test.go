// nexxo-fp: 5d8de71f
package moneyhttp_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// A request may read a bounded number of ledger rows, however long the history
// is. Count rows instead of time, so the result does not depend on the machine.
// PostgreSQL may switch to one shared plan after five calls, so "auto" repeats
// each request. The forced modes pin each kind of plan.
func TestHistoryIndependentCost(t *testing.T) {
	const history, bound = 6000, 200
	for _, tc := range []struct {
		name, mode string
		old        int // Chi's own movements, all older than everybody else's.
	}{
		{"quiet_wallet", "auto", 0},
		{"formerly_busy_wallet", "auto", 2000},
		{"quiet_wallet_shared_plan", "force_generic_plan", 0},
		{"formerly_busy_wallet_shared_plan", "force_generic_plan", 2000},
		{"formerly_busy_wallet_own_plan", "force_custom_plan", 2000},
	} {
		mode, old := tc.mode, tc.old
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t, func(c *pgxpool.Config) {
				c.MaxConns = 1 // One backend holds all pending statistics.
				c.ConnConfig.RuntimeParams["plan_cache_mode"] = mode
			})
			// Alternate 1 VND inside each pair so balances stay correct: first Chi
			// and Binh, then Alice and Binh.
			f.exec(t, "SET session_replication_role=replica")
			f.exec(t, `INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome)
                SELECT 'send',CASE g%2 WHEN 0 THEN u.id ELSE $1::uuid END,CASE g%2 WHEN 0 THEN $1::uuid ELSE u.id END,
                    gen_random_uuid(),CASE g%2 WHEN 0 THEN 'binh' ELSE u.handle END,1,'posted'
                FROM generate_series(1,$2::int+$3::int) g
                JOIN app.users u ON u.handle=CASE WHEN g<=$2 THEN 'chi' ELSE 'alice' END ORDER BY g`, binh, old, history)
			// Denials are stored but never shown. Alice cannot afford these, and
			// Chi did not ask for them.
			f.exec(t, `INSERT INTO app.decisions(kind,debit,credit,k,target,amount,outcome)
                SELECT 'send',$1,$2,gen_random_uuid(),'chi',1000000,'insufficient_funds'
                FROM generate_series(1,$3::int)`, alice, chi, history)
			f.exec(t, "RESET session_replication_role")
			f.exec(t, "VACUUM (ANALYZE) app.decisions")
			read := func() (rows int) {
				t.Helper()
				if _, err := f.pool.Exec(t.Context(), "SELECT pg_stat_force_next_flush()"); err != nil {
					t.Fatal(err)
				}
				// The next round trip proves that the backend went idle and flushed.
				if err := f.pool.Ping(t.Context()); err != nil {
					t.Fatal(err)
				}
				if err := f.db.QueryRow(t.Context(), `SELECT seq_tup_read+idx_tup_fetch FROM pg_stat_all_tables
                    WHERE relid='app.decisions'::regclass`).Scan(&rows); err != nil {
					t.Fatal(err)
				}
				return rows
			}
			sent := 0
			middle := f.journal(t, alice)[history/2].id
			// The journal scan ran on the admin connection. Publish its row counts now,
			// or they may appear up to a second later inside a measured call.
			f.exec(t, "SELECT pg_stat_force_next_flush()")
			for _, tc := range []struct {
				name string
				call func()
			}{
				{"busy wallet", func() { status(t, f.call(f.request(t, alice, "wallet", "", "")), 200) }},
				{"busy wallet, older page", func() { status(t, f.call(f.request(t, alice, "wallet?before="+middle, "", "")), 200) }},
				{"idle wallet", func() { status(t, f.call(f.request(t, chi, "wallet", "", "")), 200) }},
				{"busy sender", func() { sent++; f.addMovement(t, sent) }},
			} {
				most := 0
				for range 8 {
					before := read()
					tc.call()
					n := read() - before
					if n == 0 {
						t.Fatalf("%s: no ledger reads were counted", tc.name)
					}
					most = max(most, n)
				}
				t.Logf("%s read at most %d ledger rows", tc.name, most)
				if most > bound {
					t.Errorf("%s: expected at most %d ledger rows, read %d", tc.name, bound, most)
				}
			}
			f.history(t, chi, "1000000")
			f.page(t, alice, "999992", "", f.journal(t, alice))
		})
	}
}
