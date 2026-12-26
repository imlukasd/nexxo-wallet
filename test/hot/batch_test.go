// nexxo-fp: 63d7fc4a
package hot_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// A batch pays several recipients with one key: all of them or nobody. These
// tests share the fixture of the busy wallets, because one ordered lock over
// many wallets and shards is the hard part of a batch.

type line struct {
	to     string
	amount int64
}

func sendBatch(ctx context.Context, c *pgx.Conn, from, key string, version *int, lines ...line) (d decision, err error) {
	targets, amounts := make([]string, len(lines)), make([]int64, len(lines))
	for i, l := range lines {
		targets[i], amounts[i] = l.to, l.amount
	}
	var id *string
	err = c.QueryRow(ctx, "SELECT outcome,batch_id::text FROM app.send_batch($1,$2,$3,$4,$5)",
		from, key, targets, amounts, version).Scan(&d.outcome, &id)
	if id != nil {
		d.id = *id
	}
	return d, err
}

var firstPIN = 1

// settleBatch makes one attempt and requires its outcome.
func settleBatch(t *testing.T, c *pgx.Conn, from, key, want string, lines ...line) decision {
	t.Helper()
	d, err := sendBatch(t.Context(), c, from, key, &firstPIN, lines...)
	if err != nil || d.outcome != want || (d.id == "") != (want == "key_reused") {
		t.Fatalf("batch of %s %v: expected %s, got %+v, %v", names[from], lines, want, d, err)
	}
	return d
}

func (f *fixture) startBatch(from string, lines ...line) *call {
	f.t.Helper()
	c := f.app()
	return f.start(c, func(ctx context.Context) (decision, error) {
		return sendBatch(ctx, c, from, newKey(), &firstPIN, lines...)
	})
}

// batches compares every stored batch with raw decisions: all lines were paid
// as written, or none was.
func (f *fixture) batches(posted, denied int64) {
	f.t.Helper()
	f.same("posted batches", posted, f.number("SELECT count(*) FROM app.batches WHERE outcome='posted'"))
	f.same("denied batches", denied, f.number("SELECT count(*) FROM app.batches WHERE outcome<>'posted'"))
	f.same("batches that differ from the ledger", 0, f.number(`
        SELECT count(*) FROM app.batches b WHERE NOT COALESCE((
            SELECT count(*)=b.line_count AND sum(l.amount)=b.total AND min(l.line)=1 AND max(l.line)=b.line_count
                AND bool_and(CASE WHEN b.outcome='posted' THEN l.problem IS NULL AND d.id IS NOT NULL AND u.id IS NOT NULL AND d.kind='send' AND d.outcome='posted'
                    AND d.debit=b.debit AND d.credit=u.id AND d.target=l.target AND d.amount=l.amount
                    ELSE l.decision_id IS NULL END)
            FROM app.batch_lines l LEFT JOIN app.decisions d ON d.id=l.decision_id LEFT JOIN app.users u ON u.handle=l.target
            WHERE l.batch_id=b.id),false)`))
}

func (f *fixture) balances(want map[string]int64) {
	f.t.Helper()
	for wallet, amount := range want {
		f.same("balance of "+names[wallet], amount, f.balance(wallet))
	}
}

var dinner = []line{{"binh", 250000}, {"chi", 120000}, {"kiosk", 30000}}

// Each recipient has another amount, so a swap cannot hide behind a right total.
func TestBATCH01Amounts(t *testing.T) {
	f := setup(t)
	settleBatch(t, f.app(), alice, newKey(), "posted", dinner...)
	f.balances(map[string]int64{alice: 600000, binh: 1250000, chi: 1120000, kiosk: 1030000, shop: 1000000})
	f.ledger(3)
	f.batches(1, 0)
}

// Every line alone is affordable. The sum is not, whatever the order.
func TestBATCH01Total(t *testing.T) {
	for _, order := range [][]int{{0, 1, 2}, {2, 1, 0}, {1, 2, 0}} {
		t.Run(fmt.Sprint(order), func(t *testing.T) {
			f := setup(t)
			c, key := f.app(), newKey()
			settle(t, c, alice, "shop", 620000, newKey(), "posted")
			lines := []line{dinner[order[0]], dinner[order[1]], dinner[order[2]]}
			denied := settleBatch(t, c, alice, key, "insufficient_funds", lines...)
			f.balances(map[string]int64{alice: 380000, binh: 1000000, chi: 1000000, kiosk: 1000000})
			f.ledger(1)
			f.batches(0, 1)

			// A denial is final for its key, also once the money is there.
			settle(t, c, shop, "alice", 20000, newKey(), "posted")
			if again := settleBatch(t, c, alice, key, "insufficient_funds", lines...); again != denied {
				t.Fatal("the stored denial changed")
			}
			settleBatch(t, c, alice, newKey(), "posted", lines...)
			f.balances(map[string]int64{alice: 0, binh: 1250000, chi: 1120000, kiosk: 1030000})
			f.ledger(5)
			f.batches(1, 1)
		})
	}
}

func TestBATCH01OneDongShort(t *testing.T) {
	f := setup(t)
	c := f.app()
	settle(t, c, alice, "shop", 1, newKey(), "posted")
	settleBatch(t, c, alice, newKey(), "insufficient_funds", line{"binh", 500000}, line{"chi", 500000})
	settleBatch(t, c, alice, newKey(), "posted", line{"binh", 500000}, line{"chi", 499999})
	f.balances(map[string]int64{alice: 0, binh: 1500000, chi: 1499999})
	f.ledger(3)
	f.batches(1, 1)
}

// All bad lines are named at once, before the money is looked at, and a later
// signup changes nothing for the same key.
func TestBATCH01BadLines(t *testing.T) {
	f := setup(t)
	c, key := f.app(), newKey()
	lines := []line{{"binh", 400000}, {"nobody", 200000}, {"alice", 100000}, {"no_one", 300000}}
	settle(t, c, alice, "shop", 900000, newKey(), "posted")
	denied := settleBatch(t, c, alice, key, "line_refused", lines...)
	problems := func() []string {
		rows, err := f.db.Query(t.Context(), `SELECT COALESCE(problem,'') FROM app.batch_lines WHERE batch_id=$1 ORDER BY line`, denied.id)
		must(t, err)
		found, err := pgx.CollectRows(rows, pgx.RowTo[string])
		must(t, err)
		return found
	}
	want := []string{"", "recipient_not_found", "self_transfer", "recipient_not_found"}
	if got := problems(); !slices.Equal(got, want) {
		t.Fatalf("expected problems %q, got %q", want, got)
	}
	f.exec("INSERT INTO app.users(handle,password_phc) VALUES('nobody','synthetic')")
	if again := settleBatch(t, c, alice, key, "line_refused", lines...); again != denied || !slices.Equal(problems(), want) {
		t.Fatal("the stored denial changed after a signup")
	}
	f.balances(map[string]int64{alice: 100000, binh: 1000000})
	f.same("stored sends", 1, f.number("SELECT count(*) FROM app.decisions WHERE kind='send'"))
}

func TestBATCH01Keys(t *testing.T) {
	f := setup(t)
	c, key, single := f.app(), newKey(), newKey()
	first := settleBatch(t, c, alice, key, "posted", dinner...)
	if again := settleBatch(t, c, alice, key, "posted", dinner...); again != first {
		t.Fatal("a repeated key returned another batch")
	}
	for label, changed := range map[string][]line{
		"amount":    {{"binh", 250001}, dinner[1], dinner[2]},
		"swap":      {{"binh", 120000}, {"chi", 250000}, dinner[2]},
		"recipient": {{"shop", 250000}, dinner[1], dinner[2]},
		"order":     {dinner[1], dinner[0], dinner[2]},
		"fewer":     dinner[:2],
		"more":      append(slices.Clone(dinner), line{"shop", 1}),
	} {
		if d, err := sendBatch(t.Context(), c, alice, key, &firstPIN, changed...); err != nil || d.outcome != "key_reused" || d.id != "" {
			t.Fatalf("changed %s: expected key_reused, got %+v, %v", label, d, err)
		}
	}
	// One key is one payment, whichever way it was sent.
	settle(t, c, alice, "binh", 250000, key, "key_reused")
	if got := f.text("SELECT outcome FROM app.send($1,$2,'binh',250000)", alice, key); got != "key_reused" {
		t.Fatalf("the function of the previous image: expected key_reused, got %s", got)
	}
	settle(t, c, alice, "shop", 1000, single, "posted")
	settleBatch(t, c, alice, single, "key_reused", line{"shop", 1000})
	settleBatch(t, c, alice, single, "key_reused", dinner...)
	// Keys belong to one payer.
	settleBatch(t, c, chi, key, "posted", line{"shop", 1000}, line{"binh", 2000})
	f.balances(map[string]int64{alice: 599000, binh: 1252000, chi: 1117000, kiosk: 1030000, shop: 1002000})
	f.ledger(6)
	f.batches(2, 0)
}

// The two unique constraints do not know each other. Only the lock on the
// payer and the lookups after it keep one key from paying twice.
func TestBATCH01SameKeyAtOnce(t *testing.T) {
	batch := func(ctx context.Context, c *pgx.Conn, key string) (decision, error) {
		return sendBatch(ctx, c, alice, key, &firstPIN, line{"binh", 1000}, line{"chi", 2000})
	}
	single := func(ctx context.Context, c *pgx.Conn, key string) (decision, error) {
		return pay(ctx, c, alice, "binh", 1000, key)
	}
	type send = func(context.Context, *pgx.Conn, string) (decision, error)
	for _, tc := range []struct {
		name          string
		first, second send
		want          string
		sends         int64
	}{
		{"batch_batch", batch, batch, "posted", 2},
		{"batch_single", batch, single, "key_reused", 2},
		{"single_batch", single, batch, "key_reused", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			key := newKey()
			holder, c := f.app(), f.app()
			run(t, holder, "BEGIN")
			d, err := tc.first(t.Context(), holder, key)
			if err != nil || d.outcome != "posted" {
				t.Fatalf("first request: got %+v, %v", d, err)
			}
			second := f.start(c, func(ctx context.Context) (decision, error) { return tc.second(ctx, c, key) })
			second.waits("second request")
			run(t, holder, "COMMIT")
			<-second.done
			if second.err != nil || second.outcome != tc.want || (tc.want == "posted" && second.id != d.id) {
				t.Fatalf("second request: expected %s, got %+v, %v", tc.want, second.decision, second.err)
			}
			f.ledger(tc.sends)
		})
	}
}

func TestBATCH01Arguments(t *testing.T) {
	f := setup(t)
	c := f.app()
	many := make([]line, 21)
	for i := range many {
		many[i] = line{fmt.Sprintf("user%d", i), 1}
	}
	for label, lines := range map[string][]line{
		"none":       {},
		"too many":   many,
		"repeated":   {{"binh", 1}, {"chi", 1}, {"binh", 2}},
		"over limit": {{"binh", 600000}, {"chi", 400001}},
		"zero":       {{"binh", 1}, {"chi", 0}},
		"negative":   {{"binh", 1000}, {"chi", -1}},
		"handle":     {{"binh", 1}, {"CHI", 1}},
	} {
		if d, err := sendBatch(t.Context(), c, alice, newKey(), &firstPIN, lines...); state(err) != "22023" {
			t.Errorf("%s: expected SQLSTATE 22023, got %+v, %v", label, d, err)
		}
	}
	for label, args := range map[string]string{
		"null target":  "ARRAY['binh',NULL]::text[],ARRAY[1,1]::bigint[]",
		"null amount":  "ARRAY['binh','chi']::text[],ARRAY[1,NULL]::bigint[]",
		"uneven":       "ARRAY['binh','chi']::text[],ARRAY[1]::bigint[]",
		"null list":    "NULL::text[],ARRAY[1]::bigint[]",
		"two by two":   "ARRAY[['binh','chi'],['shop','kiosk']]::text[],ARRAY[[1,1],[1,1]]::bigint[]",
		"other bounds": "'[0:1]={binh,chi}'::text[],ARRAY[1,1]::bigint[]",
	} {
		if _, err := c.Exec(t.Context(), "SELECT app.send_batch('"+alice+"','"+newKey()+"',"+args+",1)"); state(err) != "22023" {
			t.Errorf("%s: expected SQLSTATE 22023, got %v", label, err)
		}
	}
	// The control: twenty lines are fine.
	settleBatch(t, c, alice, newKey(), "line_refused", many[:20]...)
	f.ledger(0)
	f.batches(0, 1)
}

// A batch repeats the rules of a single payment in another function. With one
// line both must decide the same and leave the same money behind.
func TestBATCH01LikeOnePayment(t *testing.T) {
	two := 2
	for _, tc := range []struct {
		name    string
		from    string
		pay     line
		version *int
		prepare func(*fixture)
		want    string
	}{
		{"posted", alice, line{"binh", 120000}, &firstPIN, nil, "posted"},
		{"whole_balance", alice, line{"binh", 1000000}, &firstPIN, nil, "posted"},
		{"too_much", alice, line{"binh", 1000000}, &firstPIN, func(f *fixture) { settle(f.t, f.app(), alice, "chi", 1, newKey(), "posted") }, "insufficient_funds"},
		{"unknown", alice, line{"nobody", 1000}, &firstPIN, nil, "recipient_not_found"},
		{"self", alice, line{"alice", 1000}, &firstPIN, nil, "self_transfer"},
		{"busy_recipient", alice, line{"shop", 120000}, &firstPIN, func(f *fixture) { f.mark(shop, 16) }, "posted"},
		{"busy_payer", shop, line{"binh", 700000}, &firstPIN, func(f *fixture) { f.mark(shop, 16); f.place(shop, 400000, 350000, 250000) }, "posted"},
		{"busy_payer_row_is_enough", shop, line{"binh", 400000}, &firstPIN, func(f *fixture) { f.mark(shop, 16); f.place(shop, 400000, 600000) }, "posted"},
		{"both_busy", shop, line{"kiosk", 1000000}, &firstPIN, func(f *fixture) { f.mark(shop, 4); f.mark(kiosk, 4); f.place(shop, 0, 999999, 1) }, "posted"},
		{"no_pin", alice, line{"binh", 1000}, nil, nil, "PN001"},
		{"old_pin", alice, line{"binh", 1000}, &firstPIN, func(f *fixture) { f.exec("UPDATE app.transfer_pins SET version=2") }, "PN001"},
		{"future_pin", alice, line{"binh", 1000}, &two, nil, "PN001"},
		{"stopped", alice, line{"binh", 1000}, &firstPIN, func(f *fixture) { f.exec("SELECT app.stop_writes('integrity')") }, "WS001"},
		{"payer_without_opening", alice, line{"binh", 1000}, &firstPIN, func(f *fixture) { f.exec("DELETE FROM app.decisions WHERE credit=$1", alice) }, "XX001"},
		{"recipient_without_opening", alice, line{"binh", 1000}, &firstPIN, func(f *fixture) { f.exec("DELETE FROM app.decisions WHERE credit=$1", binh) }, "XX001"},
		{"busy_recipient_without_opening", alice, line{"shop", 1000}, &firstPIN, func(f *fixture) { f.mark(shop, 2); f.exec("DELETE FROM app.decisions WHERE credit=$1", shop) }, "XX001"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var left [2]map[string]int64
			for i := range left {
				f := setup(t)
				if tc.prepare != nil {
					tc.prepare(f)
				}
				before := f.number("SELECT count(*) FROM app.decisions")
				var got string
				var err error
				if i == 0 {
					err = f.app().QueryRow(t.Context(), "SELECT outcome FROM app.send($1,$2,$3,$4,$5)",
						tc.from, newKey(), tc.pay.to, tc.pay.amount, tc.version).Scan(&got)
				} else {
					var d decision
					d, err = sendBatch(t.Context(), f.app(), tc.from, newKey(), tc.version, tc.pay)
					got = d.outcome
					if got == "line_refused" {
						must(t, f.db.QueryRow(t.Context(), "SELECT problem FROM app.batch_lines").Scan(&got))
					}
				}
				if err != nil {
					got = state(err)
				}
				if got != tc.want {
					t.Fatalf("%s: expected %s, got %s, %v", [2]string{"one payment", "batch"}[i], tc.want, got, err)
				}
				left[i] = map[string]int64{"rows of shop": f.row(shop)}
				for id := range names {
					left[i][names[id]] = f.balance(id)
				}
				if tc.want != "posted" {
					var denial int64
					if i == 0 && err == nil {
						denial = 1
					}
					f.same("new decisions", denial, f.number("SELECT count(*) FROM app.decisions")-before)
				}
			}
			if fmt.Sprint(left[0]) != fmt.Sprint(left[1]) {
				t.Fatalf("one payment left %v, a batch of one left %v", left[0], left[1])
			}
		})
	}
}
