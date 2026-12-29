// nexxo-fp: e830bfdf
package agent_test

import (
	"context"
	"testing"
)

// OAUTH-01, added after the independent review: the orders of two calls that the
// first set did not force.
func TestOAUTH01MoreRaces(t *testing.T) {
	ctx := t.Context()
	t.Run("the first use of a new token against the old refresh token", func(t *testing.T) {
		f := setup(t)
		first := f.signIn(gia, true)
		second := first.next()
		f.refreshes("control", "refreshed", first, second)
		tx, err := f.as("wallet_agent").Begin(ctx)
		must(t, err)
		_, err = tx.Exec(ctx, "SELECT FROM app.agent_identity($1)", second.access)
		must(t, err)
		late, app := first.next(), f.as("wallet_app")
		waits, result := f.background(app, func(ctx context.Context) (string, error) { return refresh(ctx, app, first, late) })
		waits("the old token")
		must(t, tx.Commit(ctx))
		if got, err := result(); err != nil || got != "reused" {
			t.Fatalf("expected reused, got %q, %v", got, err)
		}
		f.dead("everybody", first.access, second.access, late.access)
	})
	t.Run("the old refresh token against the first use of a new token", func(t *testing.T) {
		f := setup(t)
		first := f.signIn(gia, true)
		second, third := first.next(), first.next()
		f.refreshes("control", "refreshed", first, second)
		tx, err := f.as("wallet_app").Begin(ctx)
		must(t, err)
		if got, err := refresh(ctx, tx, first, third); err != nil || got != "refreshed" {
			t.Fatalf("expected refreshed, got %q, %v", got, err)
		}
		agent := f.as("wallet_agent")
		waits, result := f.background(agent, func(ctx context.Context) (string, error) {
			var found string
			err := agent.QueryRow(ctx, "SELECT count(*)::text FROM app.agent_identity($1)", second.access).Scan(&found)
			return found, err
		})
		waits("the first use")
		must(t, tx.Commit(ctx))
		if found, err := result(); err != nil || found != "0" {
			t.Fatalf("expected no owner, got %q, %v", found, err)
		}
		f.dead("the cancelled answer", second.access)
		f.alive("the last answer", third.access)
	})
	t.Run("a code while the password changes", func(t *testing.T) {
		f := setup(t)
		value, challenge := f.approved(gia, true)
		tx, err := f.as("wallet_app").Begin(ctx)
		must(t, err)
		_, err = tx.Exec(ctx, "SELECT app.change_password($1,1,'other',$2)", f.session(gia), random())
		must(t, err)
		k, app := keys{random(), random(), random()}, f.as("wallet_app")
		waits, result := f.background(app, func(ctx context.Context) (string, error) {
			return redeem(ctx, app, value, claudeCode, callback, challenge, k)
		})
		waits("the code")
		must(t, tx.Commit(ctx))
		if got, err := result(); err != nil || got != "expired" {
			t.Fatalf("expected expired, got %q, %v", got, err)
		}
		f.dead("the code", k.access)
	})
	t.Run("the password changes during a renewal", func(t *testing.T) {
		f := setup(t)
		k := f.signIn(gia, true)
		next := k.next()
		tx, err := f.as("wallet_app").Begin(ctx)
		must(t, err)
		if got, err := refresh(ctx, tx, k, next); err != nil || got != "refreshed" {
			t.Fatalf("expected refreshed, got %q, %v", got, err)
		}
		f.exec("SELECT app.change_password($1,1,'other',$2)", f.session(gia), random())
		must(t, tx.Commit(ctx))
		f.dead("after the change", k.access, next.access)
		f.refreshes("after the change", "unknown", next, next.next())
	})
}

// OAUTH-01: a new pair counts as used at once, although the time of the last use
// is written only once a minute.
func TestOAUTH01UsedAtOnce(t *testing.T) {
	f := setup(t)
	first := f.signIn(gia, true)
	if _, _, err := f.use(first.access); err != nil {
		t.Fatal(err)
	}
	second := first.next()
	f.refreshes("control", "refreshed", first, second)
	if _, _, err := f.use(second.access); err != nil {
		t.Fatal(err)
	}
	f.refreshes("the old one", "reused", first, first.next())
	f.dead("everybody", first.access, second.access)
}

// OAUTH-01: the 30 days begin when the user agrees, not when the code is traded.
func TestOAUTH01EndsAfterConsent(t *testing.T) {
	f := setup(t)
	value, challenge := f.approved(gia, true)
	f.exec("UPDATE app.agent_codes SET created_at=created_at-interval '40 seconds'")
	f.redeems("a slow trade", "granted", value, challenge, keys{random(), random(), random()})
	f.expect("30 days from the consent", "SELECT g.expires_at=c.created_at+interval '30 days' FROM app.agent_grants g, app.agent_codes c")
}
