// nexxo-fp: 03c78278
package hot_test

import (
	"context"
	"testing"
)

// These cases come from the independent review.

// Payers of a busy wallet queue for a shard after the stop and the PIN were
// read. What commits during that wait must still count, as it does for a payer
// who waits for an ordinary wallet.
func TestHOT02ShardWaitSeesChanges(t *testing.T) {
	for _, tc := range []struct{ name, change, want string }{
		{"write_stop", "SELECT app.stop_writes('integrity')", "WS001"},
		{"new_pin", "UPDATE app.transfer_pins SET version=2", "PN001"},
		{"nothing", "SELECT 1", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			f.mark(shop, 1)
			release := f.holdShards(shop)
			waiting := f.startPay(alice, "shop", 50000)
			waiting.waits("payment to a locked shard")
			f.exec(tc.change)
			release()
			<-waiting.done
			if got := state(waiting.err); got != tc.want {
				t.Fatalf("expected SQLSTATE %q, got %q, outcome %q", tc.want, got, waiting.outcome)
			}
			var moved int64
			if tc.want == "" {
				moved = 50000
			}
			f.same("shop", 1000000+moved, f.balance(shop))
			f.same("alice", 1000000-moved, f.balance(alice))
			f.same("stored sends", moved/50000, f.number("SELECT count(*) FROM app.decisions WHERE kind='send'"))
		})
	}
}

// Both requests would credit a random shard, so only the lock of the payer and
// the key lookup after it keep them one payment.
func TestHOT01SameKeyAtOnce(t *testing.T) {
	f := setup(t)
	f.mark(shop, 64)
	key := newKey()
	first := f.app()
	run(t, first, "BEGIN")
	d := settle(t, first, alice, "shop", 50000, key, "posted")
	c := f.app()
	second := f.start(c, func(ctx context.Context) (decision, error) { return pay(ctx, c, alice, "shop", 50000, key) })
	second.waits("same key")
	run(t, first, "COMMIT")
	second.posted("same key")
	if second.id != d.id {
		t.Fatal("one key gave two payments")
	}
	f.same("balance", 1050000, f.balance(shop))
	f.ledger(1)
}
