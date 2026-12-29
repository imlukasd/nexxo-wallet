// nexxo-fp: b04f7a6d
package hot_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// holdRow locks one wallet row until the returned function runs.
func (f *fixture) holdRow(wallet string) (release func()) {
	f.t.Helper()
	c := f.connect("postgres")
	run(f.t, c, "BEGIN")
	run(f.t, c, "SELECT FROM app.accounts WHERE id=$1 FOR UPDATE", wallet)
	return func() {
		f.t.Helper()
		run(f.t, c, "ROLLBACK")
	}
}

// Two batches name the same recipients in opposite order. A batch that locks
// line by line would take chi first here and then wait for binh, whom the
// other batch holds while it waits for chi. Each batch gets one attempt.
func TestBATCH02OppositeOrder(t *testing.T) {
	f := setup(t)
	release := f.holdRow(chi)
	a := f.startBatch(kiosk, line{"chi", 1000}, line{"binh", 2000})
	a.waits("first batch")
	b := f.startBatch(alice, line{"binh", 4000}, line{"chi", 8000})
	b.waits("second batch")
	release()
	a.posted("first batch")
	b.posted("second batch")
	f.balances(map[string]int64{binh: 1006000, chi: 1009000, kiosk: 997000, alice: 988000})
	f.ledger(4)
	f.batches(2, 0)
}

// The same with shards. Locking the ordinary wallets in one order is not
// enough if the shards follow line by line.
func TestBATCH02OppositeShards(t *testing.T) {
	f := setup(t)
	f.mark(shop, 1)
	f.mark(kiosk, 1)
	release := f.holdShards(kiosk)
	a := f.startBatch(binh, line{"kiosk", 1000}, line{"shop", 2000})
	a.waits("first batch")
	b := f.startBatch(alice, line{"shop", 4000}, line{"kiosk", 8000})
	b.waits("second batch")
	release()
	a.posted("first batch")
	b.posted("second batch")
	f.balances(map[string]int64{shop: 1006000, kiosk: 1009000})
	f.ledger(4)
	f.batches(2, 0)
}

// A busy wallet spends its shards in a batch and meets one payment that comes
// the other way, from another busy wallet and from an ordinary one.
func TestBATCH02AgainstOnePayment(t *testing.T) {
	for _, tc := range []struct{ busy, other string }{{shop, kiosk}, {kiosk, shop}, {shop, alice}, {kiosk, alice}} {
		t.Run(names[tc.busy]+"_"+names[tc.other], func(t *testing.T) {
			for _, batchFirst := range []bool{true, false} {
				f := setup(t)
				f.mark(tc.busy, 1)
				f.place(tc.busy, 0, 1000000)
				if tc.other != alice {
					f.mark(tc.other, 1)
					f.place(tc.other, 0, 1000000)
				}
				batch := func() *call { return f.startBatch(tc.busy, line{"chi", 100000}, line{names[tc.other], 500000}) }
				single := func() *call { return f.startPay(tc.other, names[tc.busy], 600000) }
				release := f.holdShards(tc.busy)
				var a, b *call
				if batchFirst {
					a = batch()
					a.waits("batch")
					b = single()
				} else {
					a = single()
					a.waits("one payment")
					b = batch()
				}
				b.waits("second request")
				release()
				a.posted("first request")
				b.posted("second request")
				f.balances(map[string]int64{tc.busy: 1000000, tc.other: 900000, chi: 1100000})
				f.ledger(3)
				f.batches(1, 0)
			}
		})
	}
}

// Both spend the same balance. Only an order in which one follows the other
// is allowed, and the loser sees what the winner left.
func TestBATCH02SpendTwice(t *testing.T) {
	lines := []line{{"binh", 400000}, {"chi", 400000}, {"kiosk", 200000}}
	for _, tc := range []struct{ finish, first, want string }{
		{"COMMIT", "batch", "insufficient_funds"}, {"COMMIT", "single", "insufficient_funds"},
		{"ROLLBACK", "batch", "posted"}, {"ROLLBACK", "single", "posted"},
	} {
		t.Run(tc.first+"_"+tc.finish, func(t *testing.T) {
			f := setup(t)
			first := f.app()
			run(t, first, "BEGIN")
			var second *call
			if tc.first == "batch" {
				settleBatch(t, first, alice, newKey(), "posted", lines...)
				second = f.startPay(alice, "shop", 300000)
			} else {
				settle(t, first, alice, "shop", 300000, newKey(), "posted")
				second = f.startBatch(alice, lines...)
			}
			second.waits("second request")
			run(t, first, tc.finish)
			<-second.done
			if second.err != nil || second.outcome != tc.want {
				t.Fatalf("second request: expected %s, got %q, %v", tc.want, second.outcome, second.err)
			}
			batchPaid := (tc.first == "batch") == (tc.finish == "COMMIT")
			want := map[string]int64{alice: 700000, shop: 1300000, binh: 1000000, chi: 1000000, kiosk: 1000000}
			if batchPaid {
				want = map[string]int64{alice: 0, shop: 1000000, binh: 1400000, chi: 1400000, kiosk: 1200000}
			}
			f.balances(want)
		})
	}
}

// What commits while a batch waits still counts, at the wallet rows and again
// at the shards.
func TestBATCH02WaitSeesChanges(t *testing.T) {
	for _, at := range []string{"row", "shard"} {
		for _, tc := range []struct{ name, change, want string }{
			{"write_stop", "SELECT app.stop_writes('integrity')", "WS001"},
			{"new_pin", "UPDATE app.transfer_pins SET version=2", "PN001"},
			{"nothing", "SELECT 1", ""},
		} {
			t.Run(at+"_"+tc.name, func(t *testing.T) {
				f := setup(t)
				var release func()
				if at == "row" {
					release = f.holdRow(chi)
				} else {
					f.mark(shop, 1)
					release = f.holdShards(shop)
				}
				waiting := f.startBatch(alice, line{"chi", 50000}, line{"shop", 70000})
				waiting.waits("batch")
				f.exec(tc.change)
				release()
				<-waiting.done
				if got := state(waiting.err); got != tc.want {
					t.Fatalf("expected SQLSTATE %q, got %q, outcome %q", tc.want, got, waiting.outcome)
				}
				var paid int64
				if tc.want == "" {
					paid = 1
				}
				f.balances(map[string]int64{alice: 1000000 - paid*120000, chi: 1000000 + paid*50000, shop: 1000000 + paid*70000})
				f.same("stored sends", paid*2, f.number("SELECT count(*) FROM app.decisions WHERE kind='send'"))
				f.batches(paid, 0)
			})
		}
	}
}

// The history relies on seq being taken after every lock wait.
func TestBATCH02SeqAfterLocks(t *testing.T) {
	f := setup(t)
	f.mark(shop, 1)
	before := f.number("SELECT last_value FROM app.decision_seq")
	release := f.holdShards(shop)
	waiting := f.startBatch(alice, line{"binh", 1000}, line{"shop", 2000})
	waiting.waits("batch")
	f.same("last seq while a batch waits", before, f.number("SELECT last_value FROM app.decision_seq"))
	release()
	waiting.posted("batch")
	f.ledger(2)
}

// The shard of a line is chosen before the locks. The owner marks one recipient
// and unmarks another meanwhile, so the trigger credits other rows than planned.
func TestBATCH02MarkingDuringBatch(t *testing.T) {
	f := setup(t)
	f.mark(kiosk, 2)
	release := f.holdRow(alice)
	out := f.startBatch(alice, dinner...)
	out.waits("batch")
	f.mark(binh, 2)
	f.mark(kiosk, 0)
	release()
	out.posted("batch")
	f.same("credit to the new shards", 250000, f.sharded(binh))
	f.same("credit to the row again", 1030000, f.row(kiosk))
	f.balances(map[string]int64{alice: 600000, binh: 1250000, chi: 1120000, kiosk: 1030000})
	f.ledger(3)
	f.batches(1, 0)
}

// A connection that dies before the commit leaves nothing, not even the header.
func TestBATCH02LostConnection(t *testing.T) {
	f := setup(t)
	c, key := f.app(), newKey()
	run(t, c, "BEGIN")
	settleBatch(t, c, alice, key, "posted", dinner...)
	f.exec("SELECT pg_terminate_backend($1)", int32(c.PgConn().PID()))
	if _, err := c.Exec(t.Context(), "COMMIT"); err == nil {
		t.Fatal("the connection survived")
	}
	f.ledger(0)
	f.batches(0, 0)
	settleBatch(t, f.app(), alice, key, "posted", dinner...)
	f.ledger(3)
	f.batches(1, 0)
}

// Batches and single payments mixed, one attempt each. Any deadlock fails, and
// each snapshot must hold all the money.
func TestBATCH02MixedLoad(t *testing.T) {
	f := setup(t)
	f.mark(shop, 4)
	f.mark(kiosk, 4)
	ids := []string{shop, alice, binh, chi, kiosk}
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), loadLimit)
	defer cancel()
	var mu sync.Mutex
	counts := map[string]int64{}
	var sends int64
	var failures []error
	var wg sync.WaitGroup
	for range 12 {
		c := f.app()
		wg.Go(func() {
			for ctx.Err() == nil {
				order := rand.Perm(len(ids))
				from := ids[order[0]]
				var lines []line
				for _, i := range order[1 : 2+rand.IntN(4)] {
					lines = append(lines, line{names[ids[i]], 1 + rand.Int64N(250000)})
				}
				var d decision
				var err error
				kind := "batch "
				if len(lines) == 1 {
					kind = "single "
					d, err = pay(t.Context(), c, from, lines[0].to, lines[0].amount*4, newKey())
				} else {
					d, err = sendBatch(t.Context(), c, from, newKey(), &firstPIN, lines...)
				}
				mu.Lock()
				counts[kind+d.outcome]++
				if kind == "single " && err == nil {
					sends++
				} else if d.outcome == "posted" {
					sends += int64(len(lines))
				}
				if err != nil {
					failures = append(failures, fmt.Errorf("%s pays %v: %w", names[from], lines, err))
				}
				mu.Unlock()
			}
		})
	}
	snapshots := 0
	enough := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(failures) > 0 || counts["batch posted"] >= 100 && counts["batch insufficient_funds"] > 0 && counts["single posted"] >= 20 && snapshots >= 100
	}
	var broken error
	for ; ctx.Err() == nil && broken == nil && (time.Since(start) < 4*time.Second || !enough()); snapshots++ {
		var total, lowest int64
		err := f.db.QueryRow(t.Context(), "SELECT sum(balance)::bigint,min(balance) FROM app.wallets").Scan(&total, &lowest)
		if err == nil && (total != 5000000 || lowest < 0) {
			err = fmt.Errorf("a snapshot holds %d with a lowest balance of %d", total, lowest)
		}
		broken = err
	}
	cancel()
	wg.Wait()
	if err := errors.Join(append(failures, broken)...); err != nil {
		t.Fatal(err)
	}
	t.Logf("%v in %d snapshots", counts, snapshots)
	if counts["batch posted"] < 100 || counts["batch insufficient_funds"] == 0 || counts["single posted"] < 20 || snapshots < 100 {
		t.Fatalf("the load was too small to prove anything: %v, %d snapshots", counts, snapshots)
	}
	f.ledger(sends)
	f.batches(counts["batch posted"], counts["batch insufficient_funds"])
}

// Every batch pays binh and chi the same, so a reader that sees one of them
// ahead of the other has seen half a batch.
func TestBATCH02NoHalfVisible(t *testing.T) {
	f := setup(t)
	f.mark(chi, 4)
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), loadLimit)
	defer cancel()
	var paid atomic.Int64
	var wg sync.WaitGroup
	for _, from := range []string{alice, shop, kiosk} {
		c := f.app()
		wg.Go(func() {
			for ctx.Err() == nil {
				d, err := sendBatch(t.Context(), c, from, newKey(), &firstPIN, line{"binh", 1}, line{"chi", 1})
				if err != nil || d.outcome != "posted" {
					t.Errorf("batch: got %+v, %v", d, err)
					return
				}
				paid.Add(1)
			}
		})
	}
	snapshots, half := 0, int64(0)
	enough := func() bool { return t.Failed() || paid.Load() >= 50 && snapshots >= 50 }
	for ; ctx.Err() == nil && half == 0 && (time.Since(start) < time.Second || !enough()); snapshots++ {
		half = f.number(`SELECT abs((SELECT balance FROM app.wallets WHERE id=$1)-(SELECT balance FROM app.wallets WHERE id=$2))
            + abs((SELECT count(*) FROM app.batches)*2 - (SELECT count(*) FROM app.decisions WHERE kind='send'))`, binh, chi)
	}
	cancel()
	wg.Wait()
	if half != 0 {
		t.Fatal("a snapshot shows half a batch")
	}
	if paid.Load() < 50 || snapshots < 50 {
		t.Fatalf("the load was too small to prove anything: %d batches, %d snapshots", paid.Load(), snapshots)
	}
	f.ledger(2 * paid.Load())
}

func TestBATCH02Privileges(t *testing.T) {
	f := setup(t)
	c := f.app()
	settleBatch(t, c, alice, newKey(), "posted", dinner...)
	for _, sql := range []string{
		"SELECT FROM app.batches", "SELECT FROM app.batch_lines",
		"UPDATE app.batches SET total=1", "DELETE FROM app.batches", "TRUNCATE app.batches CASCADE",
		"INSERT INTO app.batches DEFAULT VALUES", "INSERT INTO app.batch_lines DEFAULT VALUES",
		"UPDATE app.batch_lines SET amount=1", "DELETE FROM app.batch_lines", "DELETE FROM app.batch_receipts",
	} {
		if _, err := c.Exec(t.Context(), sql); state(err) != "42501" && state(err) != "55000" {
			t.Errorf("%s: expected a refusal, got %v", sql, err)
		}
	}
	run(t, c, "SELECT FROM app.batch_receipts")
	f.ledger(3)
	f.batches(1, 0)
}
