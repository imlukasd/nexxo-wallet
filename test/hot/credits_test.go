// nexxo-fp: 76ec5410
package hot_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestHOT01ParallelCredits(t *testing.T) {
	const payers, workers = 200, 16
	f := setup(t)
	f.exec("INSERT INTO app.users(handle,password_phc) SELECT 'payer'||g,'synthetic' FROM generate_series(1,$1::int) g", payers)
	f.exec(`INSERT INTO app.transfer_pins(user_id,pin_phc,version,tries)
        SELECT id,'synthetic',1,0 FROM app.users WHERE handle LIKE 'payer%'`)
	rows, err := f.db.Query(t.Context(), "SELECT id::text FROM app.users WHERE handle LIKE 'payer%'")
	must(t, err)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	must(t, err)
	f.mark(shop, 16)

	queue := make(chan string, payers)
	for _, id := range ids {
		queue <- id
	}
	close(queue)
	failures := make(chan error, payers)
	var wg sync.WaitGroup
	for range workers {
		c := f.app()
		wg.Go(func() {
			for id := range queue {
				if d, err := pay(t.Context(), c, id, "shop", 1000, newKey()); err != nil || d.outcome != "posted" {
					failures <- fmt.Errorf("got %q, %w", d.outcome, err)
				}
			}
		})
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
	f.same("balance", 1200000, f.balance(shop))
	f.same("wallet row", 1000000, f.row(shop))
	f.same("money in shards", 200000, f.sharded(shop))
	if used := f.number("SELECT count(*) FROM app.balance_shards WHERE wallet=$1 AND balance>0", shop); used < 8 {
		t.Fatalf("200 credits reached only %d of 16 shards", used)
	}
	f.ledger(payers)
}

// The shard of a payment is random, so two payments meet once in 16 tries.
func TestHOT01PayersDoNotWait(t *testing.T) {
	for _, tc := range []struct {
		name          string
		shards, tries int
		free          bool
	}{
		{"ordinary_wallet_waits", 0, 6, false},
		{"one_shard_waits", 1, 1, false},
		{"other_shard_does_not_wait", 16, 6, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			if tc.shards > 0 {
				f.mark(shop, tc.shards)
			}
			first, second := f.app(), f.hurried()
			run(t, first, "BEGIN")
			settle(t, first, alice, "shop", 50000, newKey(), "posted")
			var sent int64
			for range tc.tries {
				d, err := pay(t.Context(), second, binh, "shop", 30000, newKey())
				if err == nil && d.outcome == "posted" {
					sent++
					break
				}
				if state(err) != "55P03" {
					t.Fatalf("expected posted or a lock timeout, got %q, %v", d.outcome, err)
				}
			}
			if (sent == 1) != tc.free {
				t.Fatalf("payments that did not wait for the first payer: %d", sent)
			}
			run(t, first, "COMMIT")
			f.same("balance", 1050000+sent*30000, f.balance(shop))
			if tc.shards > 0 {
				f.ledger(1 + sent)
			}
		})
	}
}

func TestHOT01SpendShards(t *testing.T) {
	even := make([]int64, 16)
	for i := range even {
		even[i] = 62500
	}
	for _, tc := range []struct {
		name          string
		row           int64
		shards        []int64
		amount        int64
		left, sharded int64
	}{
		{"all_in_shards", 0, even, 1000000, 0, 0},
		{"row_too_small", 200000, []int64{300000, 0, 500000}, 900000, 100000, 0},
		{"row_is_enough", 600000, []int64{150000, 250000}, 500000, 100000, 400000},
		{"row_is_exactly_enough", 600000, []int64{400000}, 600000, 0, 400000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			f.mark(shop, 16)
			f.place(shop, tc.row, tc.shards...)
			settle(t, f.app(), shop, "alice", tc.amount, newKey(), "posted")
			f.same("wallet row", tc.left, f.row(shop))
			f.same("money in shards", tc.sharded, f.sharded(shop))
			f.same("recipient", 1000000+tc.amount, f.balance(alice))
			f.ledger(1)
		})
	}
}

// Two payments of 600,000 from 1,000,000 that is only in shards.
func TestHOT01SpendTwice(t *testing.T) {
	for finish, want := range map[string]string{"COMMIT": "insufficient_funds", "ROLLBACK": "posted"} {
		t.Run(finish, func(t *testing.T) {
			f := setup(t)
			f.mark(shop, 16)
			f.place(shop, 0, 400000, 350000, 250000)
			first := f.app()
			run(t, first, "BEGIN")
			settle(t, first, shop, "alice", 600000, newKey(), "posted")
			second := f.startPay(shop, "binh", 600000)
			second.waits("second payment")
			run(t, first, finish)
			<-second.done
			if second.err != nil || second.outcome != want {
				t.Fatalf("second payment: expected %s, got %q, %v", want, second.outcome, second.err)
			}
			f.same("balance", 400000, f.balance(shop))
			if finish == "COMMIT" {
				f.ledger(2)
			} else {
				f.ledger(1)
			}
		})
	}
}

// Money that is not committed cannot be spent, and nobody waits for it.
func TestHOT01UncommittedCredit(t *testing.T) {
	for finish, want := range map[string]string{"COMMIT": "posted", "ROLLBACK": "insufficient_funds"} {
		t.Run(finish, func(t *testing.T) {
			f := setup(t)
			f.mark(shop, 16)
			payer, owner := f.app(), f.hurried()
			settle(t, owner, shop, "binh", 900000, newKey(), "posted")
			run(t, payer, "BEGIN")
			settle(t, payer, alice, "shop", 500000, newKey(), "posted")
			early := newKey()
			denied := settle(t, owner, shop, "chi", 300000, early, "insufficient_funds")
			run(t, payer, finish)
			if again := settle(t, owner, shop, "chi", 300000, early, "insufficient_funds"); again != denied {
				t.Fatal("the first decision changed after the credit was settled")
			}
			settle(t, owner, shop, "chi", 300000, newKey(), want)
			if finish == "COMMIT" {
				f.same("balance", 300000, f.balance(shop))
				f.ledger(4)
			} else {
				f.same("balance", 100000, f.balance(shop))
				f.ledger(3)
			}
		})
	}
}

func TestHOT01RefusalsDoNotWait(t *testing.T) {
	f := setup(t)
	f.mark(shop, 16)
	c := f.hurried()
	settle(t, c, shop, "binh", 100000, newKey(), "posted")
	settle(t, c, alice, "binh", 950000, newKey(), "posted")
	f.place(shop, 400000, 500000)
	release := f.holdShards(shop)
	settle(t, c, shop, "binh", 1000000, newKey(), "insufficient_funds")
	settle(t, c, alice, "shop", 60000, newKey(), "insufficient_funds")
	settle(t, c, shop, "nobody", 1000000, newKey(), "recipient_not_found")
	settle(t, c, shop, "shop", 1000000, newKey(), "self_transfer")
	// The control: payments that need a shard do wait.
	for _, p := range []struct {
		from, to string
		amount   int64
	}{{chi, "shop", 1}, {shop, "binh", 900000}} {
		if d, err := pay(t.Context(), c, p.from, p.to, p.amount, newKey()); state(err) != "55P03" {
			t.Fatalf("%s pays %s: expected a lock timeout, got %q, %v", names[p.from], p.to, d.outcome, err)
		}
	}
	release()
	f.ledger(6)
}

func TestHOT01ReplayAcrossMarking(t *testing.T) {
	f := setup(t)
	c := f.app()
	before, during := newKey(), newKey()
	first := settle(t, c, alice, "shop", 100000, before, "posted")
	f.mark(shop, 16)
	if again := settle(t, c, alice, "shop", 100000, before, "posted"); again != first {
		t.Fatal("marking the wallet changed an earlier decision")
	}
	second := settle(t, c, alice, "shop", 50000, during, "posted")
	f.same("money in shards", 50000, f.sharded(shop))
	f.mark(shop, 0)
	for key, want := range map[string]decision{before: first, during: second} {
		amount := map[string]int64{before: 100000, during: 50000}[key]
		if again := settle(t, c, alice, "shop", amount, key, "posted"); again != want {
			t.Fatal("unmarking the wallet changed an earlier decision")
		}
		settle(t, c, alice, "shop", amount+1, key, "key_reused")
	}
	f.ledger(2)
	// New credits use the row again. The old shards still count and can be spent.
	settle(t, c, alice, "shop", 20000, newKey(), "posted")
	f.same("wallet row", 1120000, f.row(shop))
	f.same("money in shards", 50000, f.sharded(shop))
	settle(t, c, shop, "binh", 1000000, newKey(), "posted")
	settle(t, c, shop, "binh", 170000, newKey(), "posted")
	f.same("balance", 0, f.balance(shop))
	f.ledger(5)
}
