// nexxo-fp: 8cd19c51
package agent_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

// PREP-02: a payment is still running when the time of its intent ends. Nobody
// may be told "expired" and see it paid a moment later.
func TestPREP02ExpiresDuringPayment(t *testing.T) {
	for name, want := range map[string]string{"paid": "posted", "undone": "expired"} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.pins()
			digest, _ := f.connect(gia)
			id, key := f.open(digest, lunch...)
			f.exec("UPDATE app.intents SET expires_at=clock_timestamp()+interval '2 seconds' WHERE id=$1", id)
			tx, err := f.as("wallet_app").Begin(t.Context())
			must(t, err)
			must(t, claim(t.Context(), tx, gia, key, lunch...))
			outcome, first, err := send(t.Context(), tx, gia, key, lunch...)
			if err != nil || outcome != "posted" {
				t.Fatalf("expected a running payment, got %q, %v", outcome, err)
			}
			f.exec("SELECT pg_sleep_until(expires_at) FROM app.intents WHERE id=$1", id)

			assistant := f.as("wallet_agent")
			asks, asked := f.background(assistant, func(ctx context.Context) (state string, err error) {
				err = assistant.QueryRow(ctx, "SELECT state FROM app.agent_intent($1,$2)", digest, id).Scan(&state)
				return state, err
			})
			asks("the assistant")
			tab := f.as("wallet_app")
			retries, retried := f.background(tab, func(ctx context.Context) (again string, err error) {
				err = pgx.BeginFunc(ctx, tab, func(tx pgx.Tx) error {
					if err := claim(ctx, tx, gia, key, lunch...); err != nil {
						return err
					}
					_, again, err = send(ctx, tx, gia, key, lunch...)
					return err
				})
				return again, err
			})
			retries("the retry")
			if want == "posted" {
				must(t, tx.Commit(t.Context()))
			} else {
				must(t, tx.Rollback(t.Context()))
			}
			if state, err := asked(); err != nil || state != want {
				t.Fatalf("expected %s, got %q, %v", want, state, err)
			}
			again, err := retried()
			if want == "posted" {
				if err != nil || again != first {
					t.Fatalf("expected the receipt %s, got %q, %v", first, again, err)
				}
				f.sends(1)
			} else {
				refused(t, "a retry after the time", err, "IT001")
				f.sends(0)
			}
		})
	}
}

// PREP-02: a server that does not know intents, such as the previous one, must
// not pay under the key of an intent, whatever it sends.
func TestPREP02ServerWithoutClaim(t *testing.T) {
	f := setup(t)
	f.pins()
	digest, _ := f.connect(gia)
	other := [][]line{{{"hoa", 1}}, {{"hoa", 1}, {"khoa", 2}}}
	for n, lines := range [][]line{lunch, dinner} {
		_, open := f.open(digest, lines...)
		first, second := append([]line{{"khoa", int64(n + 1)}}, lines[:n]...), append([]line{{"khoa", int64(n + 3)}}, lines[:n]...)
		late, lateKey := f.open(digest, first...)
		f.expire(late)
		gone, goneKey := f.open(digest, second...)
		_, err := dismiss(t.Context(), f.as("wallet_app"), gia, gone)
		must(t, err)
		for _, p := range []struct {
			label, key string
			stored     []line
		}{{"open", open, lines}, {"expired", lateKey, first}, {"dismissed", goneKey, second}} {
			for _, sent := range [][]line{p.stored, other[n]} {
				_, _, err := send(t.Context(), f.as("wallet_app"), gia, p.key, sent...)
				refused(t, p.label, err, "IT003")
			}
		}
		// A claim covers its own intent and nothing else.
		err = pgx.BeginFunc(t.Context(), f.as("wallet_app"), func(tx pgx.Tx) error {
			must(t, claim(t.Context(), tx, gia, open, lines...))
			_, _, err := send(t.Context(), tx, gia, goneKey, lines...)
			return err
		})
		refused(t, "the claim of another intent", err, "IT003")
		f.sends(0)
	}
	f.expect("no batch either", "SELECT count(*)=0 FROM app.batches")
	// The same keys mean nothing for somebody else, and ordinary keys still pay.
	_, key := f.open(digest, line{"hoa", 11})
	for _, p := range []struct{ owner, key string }{{hoa, key}, {gia, "30000000-0000-4000-8000-000000000002"}} {
		if outcome, _, err := send(t.Context(), f.as("wallet_app"), p.owner, p.key, line{"khoa", 5}); err != nil || outcome != "posted" {
			t.Fatalf("expected an ordinary payment, got %q, %v", outcome, err)
		}
	}
	f.confirm(gia, key, "posted", line{"hoa", 11})
}

// PREP-02: with an older snapshot the answer could be "expired" for a paid intent.
func TestPREP02NeedsReadCommitted(t *testing.T) {
	f := setup(t)
	digest, _ := f.connect(gia)
	id, _ := f.open(digest, lunch...)
	for _, level := range []pgx.TxIsoLevel{pgx.RepeatableRead, pgx.Serializable} {
		tx, err := f.as("wallet_agent").BeginTx(t.Context(), pgx.TxOptions{IsoLevel: level})
		must(t, err)
		_, err = tx.Exec(t.Context(), "SELECT FROM app.agent_intent($1,$2)", digest, id)
		refused(t, string(level), err, "25000")
		must(t, tx.Rollback(t.Context()))
	}
}
