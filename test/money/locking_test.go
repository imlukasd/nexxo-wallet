// nexxo-fp: 383387be
package money_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func testWalletLocks(t *testing.T, admin *pgx.Conn) {
	for _, finish := range []string{"COMMIT", "ROLLBACK"} {
		t.Run("DB02_wait_"+finish, func(t *testing.T) {
			f := newFixture(t, admin, "wait_"+finish)
			second := connect(t, f.db, "wallet_app")
			first := decide(t, f.app, expectedSend{"", alice, key, "bob", bob, "posted", 600000})
			// A sender-only lock would also serialize these two spends.
			// Probe both specific wallet rows before releasing the writer.
			probe := connect(t, f.db, "wallet_migrator")
			run(t, probe, "SET ROLE wallet_owner")
			for _, id := range []string{alice, bob} {
				_, err := probe.Exec(t.Context(), "SELECT id FROM app.accounts WHERE id=$1 FOR UPDATE NOWAIT", id)
				state(t, err, "55P03")
			}
			run(t, second, beginSend)
			next := expectedSend{"", alice, k2, "carol", carol, "posted", 600000}
			if finish == "COMMIT" {
				next.Outcome = "insufficient_funds"
			}
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			done := make(chan struct{})
			var r reply
			var queryErr error
			pid := int(second.PgConn().PID())
			go func() {
				defer close(done)
				r, queryErr = callSend(ctx, second, next)
			}()
			defer func() { cancel(); <-done }()
			for {
				var blocked bool
				if err := f.observer.QueryRow(ctx, `SELECT $1::int=ANY(pg_blocking_pids($2))`,
					int(f.app.PgConn().PID()), pid).Scan(&blocked); err != nil {
					t.Fatal(err)
				}
				if blocked {
					break
				}
				select {
				case <-done:
					t.Fatalf("second writer did not wait: %v", queryErr)
				case <-time.After(10 * time.Millisecond):
				}
			}
			run(t, f.app, finish)
			<-done
			next = verifyReply(t, next, r, queryErr)
			run(t, second, "COMMIT")
			if finish == "COMMIT" {
				observe(t, f, []expectedSend{first, next}, 400000, 1600000, 1000000)
			} else {
				observe(t, f, []expectedSend{next}, 400000, 1000000, 1600000)
			}
		})
	}
}
