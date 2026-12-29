// nexxo-fp: 788f5670
package hot_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Both payments need the shards of both wallets. If each locked its own first
// and the other's later, this order would end in a deadlock every time. Random
// load rarely finds it.
func TestHOT02TwoBusyWallets(t *testing.T) {
	for first, second := range map[string]string{shop: kiosk, kiosk: shop} {
		t.Run(names[first]+"_first", func(t *testing.T) {
			f := setup(t)
			for _, wallet := range []string{shop, kiosk} {
				f.mark(wallet, 1)
				f.place(wallet, 0, 1000000)
			}
			release := f.holdShards(first)
			a := f.startPay(first, names[second], 600000)
			a.waits("first payment")
			b := f.startPay(second, names[first], 600000)
			b.waits("second payment")
			release()
			a.posted("first payment")
			b.posted("second payment")
			f.same("first balance", 1000000, f.balance(first))
			f.same("second balance", 1000000, f.balance(second))
			f.ledger(2)
		})
	}
}

// The payer holds its row and waits for the shard. The busy wallet then locks
// its own row and waits for the payer. The payer's insert refers to that row,
// so the lock on it must not block a foreign key check. The cycle needs the
// busy wallet to have the lower ID, which the shop has.
func TestHOT02BusyAndOrdinaryWallet(t *testing.T) {
	for _, busy := range []string{shop, kiosk} {
		t.Run(names[busy], func(t *testing.T) {
			f := setup(t)
			f.mark(busy, 1)
			release := f.holdShards(busy)
			in := f.startPay(alice, names[busy], 50000)
			in.waits("payment to the busy wallet")
			out := f.startPay(busy, "alice", 30000)
			out.waits("payment from the busy wallet")
			release()
			in.posted("payment to the busy wallet")
			out.posted("payment from the busy wallet")
			f.same("busy balance", 1020000, f.balance(busy))
			f.same("ordinary balance", 980000, f.balance(alice))
			f.ledger(2)
		})
	}
}

// A shard that appears between reading and resetting the shards could take a
// credit that the reset then destroys. The owner has to wait for the payment.
func TestHOT02MarkingWaitsForPayment(t *testing.T) {
	f := setup(t)
	f.mark(shop, 1)
	f.place(shop, 0, 1000000)
	release := f.holdShards(shop)
	out := f.startPay(shop, "alice", 600000)
	out.waits("payment that empties the shards")
	owner := f.connect("wallet_migrator")
	run(t, owner, "SET ROLE wallet_owner")
	marking := f.start(owner, func(ctx context.Context) (decision, error) {
		_, err := owner.Exec(ctx, "SELECT app.mark_busy($1,64)", shop)
		return decision{}, err
	})
	marking.waits("adding shards during a payment")
	release()
	out.posted("payment that empties the shards")
	<-marking.done
	must(t, marking.err)
	f.same("shards", 64, f.number("SELECT count(*) FROM app.balance_shards WHERE wallet=$1", shop))
	f.same("balance", 400000, f.balance(shop))
	f.ledger(1)
}

// A credit can become visible after one with a higher seq. The gap stays short
// only if seq is taken after the lock waits, as the architecture requires.
func TestHOT02SeqAfterLocks(t *testing.T) {
	f := setup(t)
	f.mark(shop, 1)
	first := f.app()
	run(t, first, "BEGIN")
	d := settle(t, first, alice, "shop", 50000, newKey(), "posted")
	var seq int64
	must(t, first.QueryRow(t.Context(), "SELECT seq FROM app.journal WHERE id=$1", d.id).Scan(&seq))
	second := f.startPay(binh, "shop", 30000)
	second.waits("payment to the same shard")
	f.same("last seq while a payer waits", seq, f.number("SELECT last_value FROM app.decision_seq"))
	run(t, first, "COMMIT")
	second.posted("payment to the same shard")
	f.same("balance", 1080000, f.balance(shop))
	f.ledger(2)
}

// Every payment gets one attempt, so any deadlock fails the test. Meanwhile
// each snapshot must hold all the money.
func TestHOT02MixedLoad(t *testing.T) {
	f := setup(t)
	f.mark(shop, 4)
	f.mark(kiosk, 4)
	ids := []string{shop, alice, binh, chi, kiosk}
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), loadLimit)
	defer cancel()
	var mu sync.Mutex
	counts := map[string]int64{}
	var failures []error
	var wg sync.WaitGroup
	for range 12 {
		c := f.app()
		wg.Go(func() {
			for ctx.Err() == nil {
				// Half of the payments involve both busy wallets.
				from, to := ids[rand.IntN(5)], ids[rand.IntN(5)]
				if rand.IntN(2) == 0 {
					from, to = shop, kiosk
					if rand.IntN(2) == 0 {
						from, to = to, from
					}
				}
				if from == to {
					continue
				}
				// Not the context of the load: a canceled payment proves nothing.
				d, err := pay(t.Context(), c, from, names[to], 1+rand.Int64N(700000), newKey())
				mu.Lock()
				counts[d.outcome]++
				if err != nil {
					failures = append(failures, fmt.Errorf("%s pays %s: %w", names[from], names[to], err))
				}
				mu.Unlock()
			}
		})
	}
	snapshots := 0
	enough := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(failures) > 0 || counts["posted"] >= 100 && counts["insufficient_funds"] > 0 && snapshots >= 100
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
	if counts["posted"] < 100 || counts["insufficient_funds"] == 0 || snapshots < 100 {
		t.Fatalf("the load was too small to prove anything: %v, %d snapshots", counts, snapshots)
	}
	f.ledger(counts["posted"] + counts["insufficient_funds"])
}

func TestHOT02Privileges(t *testing.T) {
	f := setup(t)
	f.mark(shop, 4)
	f.place(shop, 0, 1000000)
	refuse := func(c *pgx.Conn, want, sql string, args ...any) {
		t.Helper()
		if _, err := c.Exec(t.Context(), sql, args...); state(err) != want {
			t.Fatalf("%s: expected SQLSTATE %s, got %v", sql, want, err)
		}
	}
	runtime := f.app()
	for _, sql := range []string{
		"SELECT FROM app.balance_shards", "SELECT FROM app.busy_wallets",
		"UPDATE app.balance_shards SET balance=balance+1", "DELETE FROM app.balance_shards", "TRUNCATE app.balance_shards",
		"INSERT INTO app.balance_shards(wallet,shard,balance) VALUES('" + shop + "',60,1)",
		"UPDATE app.busy_wallets SET shards=0", "DELETE FROM app.busy_wallets",
		"INSERT INTO app.busy_wallets(wallet,shards) VALUES('" + alice + "',1)",
		"SELECT app.mark_busy('" + shop + "',1)",
	} {
		refuse(runtime, "42501", sql)
	}
	refuse(f.db, "23514", "UPDATE app.balance_shards SET balance=-1 WHERE wallet=$1 AND shard=1", shop)

	owner := f.connect("wallet_migrator")
	run(t, owner, "SET ROLE wallet_owner")
	for _, shards := range []int{-1, 65} {
		if _, err := owner.Exec(t.Context(), "SELECT app.mark_busy($1,$2)", shop, shards); err == nil {
			t.Fatalf("%d shards were accepted", shards)
		}
	}
	for label, wallet := range map[string]string{
		"demo cash":      "00000000-0000-0000-0000-000000000000",
		"unknown wallet": "10000000-0000-4000-8000-0000000000ff",
	} {
		if _, err := owner.Exec(t.Context(), "SELECT app.mark_busy($1,4)", wallet); err == nil {
			t.Fatalf("%s was marked as busy", label)
		}
	}
	// Fewer shards or none must never delete money.
	for _, shards := range []int{2, 0, 4} {
		run(t, owner, "SELECT app.mark_busy($1,$2)", shop, shards)
		f.same("shards", 4, f.number("SELECT count(*) FROM app.balance_shards WHERE wallet=$1", shop))
		f.same("balance", 1000000, f.balance(shop))
	}
	f.ledger(0)
}
