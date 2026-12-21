// nexxo-fp: 383387be
package money_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const probeWallet = `SELECT id FROM app.accounts WHERE id=$1 FOR UPDATE NOWAIT`

func testWalletLocks(t *testing.T, admin *pgx.Conn) {
	// RACE-01: only the sender is shared. Keep the original DB-02 case names.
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
				_, err := probe.Exec(t.Context(), probeWallet, id)
				state(t, err, "55P03")
			}
			next := expectedSend{"", alice, k2, "carol", carol, "posted", 600000}
			if finish == "COMMIT" {
				next.Outcome = "insufficient_funds"
			}
			next = blockedSend(t, f.observer, f.app, second, next, func() {
				run(t, f.app, finish)
			})
			if finish == "COMMIT" {
				observe(t, f, []expectedSend{first, next}, 400000, 1600000, 1000000)
			} else {
				observe(t, f, []expectedSend{next}, 400000, 1000000, 1600000)
			}
		})
	}

	for _, tc := range []struct {
		name, outcome string
		amount        int64
	}{
		{"replay", "posted", 600000},
		{"changed_amount", "key_reused", 700000},
	} {
		t.Run("RACE02_"+tc.name, func(t *testing.T) {
			f := newFixture(t, admin, tc.name)
			second := connect(t, f.db, "wallet_app")
			first := decide(t, f.app, expectedSend{"", alice, key, "bob", bob, "posted", 600000})
			next := expectedSend{"", alice, key, "bob", bob, tc.outcome, tc.amount}
			if tc.outcome == "posted" {
				next.ID = first.ID
			}
			blockedSend(t, f.observer, f.app, second, next, func() {
				run(t, f.app, "COMMIT")
			})
			observe(t, f, []expectedSend{first}, 400000, 1600000, 1000000)
		})
	}

	t.Run("RACE02_opposite_directions", func(t *testing.T) {
		f := newFixture(t, admin, "opposite")
		second := connect(t, f.db, "wallet_app")
		first := decide(t, f.app, expectedSend{"", alice, key, "bob", bob, "posted", 600000})
		next := expectedSend{"", bob, k2, "alice", alice, "posted", 200000}
		next = blockedSend(t, f.observer, f.app, second, next, func() {
			run(t, f.app, "COMMIT")
		})
		observe(t, f, []expectedSend{first, next}, 600000, 1400000, 1000000)
	})
	testLockOrder(t, admin)
}

// Hold only the higher UUID (Bob). A writer blocked there must already
// hold Alice, regardless of which wallet initiated the payment.
func testLockOrder(t *testing.T, admin *pgx.Conn) {
	for _, tc := range []struct {
		name string
		send expectedSend
		a, b int64
	}{
		{"alice_to_bob", expectedSend{"", alice, key, "bob", bob, "posted", 600000}, 400000, 1600000},
		{"bob_to_alice", expectedSend{"", bob, k2, "alice", alice, "posted", 200000}, 1200000, 800000},
	} {
		t.Run("RACE02_lock_order_"+tc.name, func(t *testing.T) {
			f := newFixture(t, admin, tc.name)
			holder := connect(t, f.db, "wallet_migrator")
			probe := connect(t, f.db, "wallet_migrator")
			run(t, holder, "SET ROLE wallet_owner")
			run(t, probe, "SET ROLE wallet_owner")
			run(t, holder, "BEGIN")
			run(t, holder, probeWallet, bob)
			// Autocommit releases this control lock before the writer starts.
			run(t, probe, probeWallet, alice)
			sent := blockedSend(t, f.observer, holder, f.app, tc.send, func() {
				_, err := probe.Exec(t.Context(), probeWallet, alice)
				state(t, err, "55P03")
				run(t, holder, "ROLLBACK")
			})
			observe(t, f, []expectedSend{sent}, tc.a, tc.b, 1000000)
		})
	}
}

// Release the blocker only after PostgreSQL confirms this exact wait.
// Use one attempt: a retry could hide a deadlock or change the schedule.
func blockedSend(t *testing.T, observer, blocker, writer *pgx.Conn, want expectedSend, release func()) expectedSend {
	t.Helper()
	run(t, writer, beginSend)
	pid, blockerPID := int(writer.PgConn().PID()), int(blocker.PgConn().PID())
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	done := make(chan struct{})
	var r reply
	var queryErr error
	go func() {
		defer close(done)
		r, queryErr = callSend(ctx, writer, want)
	}()
	defer func() { cancel(); <-done }()
	for {
		var blocked bool
		if err := observer.QueryRow(ctx, `SELECT $1::int=ANY(pg_blocking_pids($2))`,
			blockerPID, pid).Scan(&blocked); err != nil {
			t.Fatalf("observing writer %d waiting for %d: %v", pid, blockerPID, err)
		}
		if blocked {
			t.Logf("writer %d blocked by %d", pid, blockerPID)
			break
		}
		select {
		case <-done:
			t.Fatalf("writer %d did not wait for %d: outcome=%q error=%v", pid, blockerPID, r.Outcome, queryErr)
		case <-time.After(10 * time.Millisecond):
		}
	}
	release()
	<-done
	result := verifyReply(t, want, r, queryErr)
	run(t, writer, "COMMIT")
	return result
}
