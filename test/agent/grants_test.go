// nexxo-fp: 661a5792
package agent_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

// OAUTH-01: a connection that the user made by signing in. These tests call the
// database as the wallet does. A code is what the browser carries to the
// assistant, and the keys are what the assistant gets for it.

const (
	claudeCode = "https://claude.ai/oauth/claude-code-client-metadata"
	callback   = "http://localhost:48549/callback"
)

// keys are the digests of one answer to the assistant. The family stays the same
// for the whole connection, the other two are new every time.
type keys struct{ family, refresh, access []byte }

func (k keys) next() keys { return keys{k.family, random(), random()} }

func approve(ctx context.Context, q querier, session []byte, version int, code, challenge []byte, canPrepare bool) (ok bool, err error) {
	err = q.QueryRow(ctx, "SELECT app.approve_grant($1,$2,$3,$4,'Claude Code',$5,$6,$7)",
		session, version, code, claudeCode, callback, challenge, canPrepare).Scan(&ok)
	return ok, err
}

func redeem(ctx context.Context, q querier, code []byte, client, redirect string, challenge []byte, k keys) (outcome string, err error) {
	err = q.QueryRow(ctx, "SELECT outcome FROM app.redeem_code($1,$2,$3,$4,$5,$6,$7)",
		code, client, redirect, challenge, k.family, k.refresh, k.access).Scan(&outcome)
	return outcome, err
}

func refresh(ctx context.Context, q querier, old, next keys) (outcome string, err error) {
	err = q.QueryRow(ctx, "SELECT outcome FROM app.refresh_grant($1,$2,$3,$4,$5)",
		claudeCode, old.family, old.refresh, next.refresh, next.access).Scan(&outcome)
	return outcome, err
}

func (f *fixture) version(user string) (version int) {
	f.t.Helper()
	must(f.t, f.db.QueryRow(f.t.Context(), "SELECT auth_version FROM app.users WHERE id=$1", user).Scan(&version))
	return version
}

// approved returns a fresh code of this user and the challenge it is bound to.
func (f *fixture) approved(user string, canPrepare bool) (code, challenge []byte) {
	f.t.Helper()
	code, challenge = random(), random()
	ok, err := approve(f.t.Context(), f.as("wallet_app"), f.session(user), f.version(user), code, challenge, canPrepare)
	if err != nil || !ok {
		f.t.Fatalf("expected a code, got %v, %v", ok, err)
	}
	return code, challenge
}

// signIn is the whole way of an honest user.
func (f *fixture) signIn(user string, canPrepare bool) keys {
	f.t.Helper()
	code, challenge := f.approved(user, canPrepare)
	k := keys{random(), random(), random()}
	f.redeems("the code", "granted", code, challenge, k)
	return k
}

func (f *fixture) redeems(label, want string, code, challenge []byte, k keys) {
	f.t.Helper()
	got, err := redeem(f.t.Context(), f.as("wallet_app"), code, claudeCode, callback, challenge, k)
	if err != nil || got != want {
		f.t.Fatalf("%s: expected %s, got %q, %v", label, want, got, err)
	}
}

func (f *fixture) refreshes(label, want string, old, next keys) {
	f.t.Helper()
	got, err := refresh(f.t.Context(), f.as("wallet_app"), old, next)
	if err != nil || got != want {
		f.t.Fatalf("%s: expected %s, got %q, %v", label, want, got, err)
	}
}

// use is what /mcp does first on every request.
func (f *fixture) use(access []byte) (handle string, canPrepare bool, err error) {
	f.t.Helper()
	err = f.as("wallet_agent").QueryRow(f.t.Context(), "SELECT handle,can_prepare FROM app.agent_identity($1)", access).Scan(&handle, &canPrepare)
	return handle, canPrepare, err
}

func (f *fixture) alive(label string, access []byte) {
	f.t.Helper()
	var balance string
	if err := f.as("wallet_agent").QueryRow(f.t.Context(), "SELECT balance FROM app.agent_balance($1)", access).Scan(&balance); err != nil {
		f.t.Fatalf("%s: expected a balance, got %v", label, err)
	}
}

// dead looks from a connection of its own, so an ending that was rolled back shows.
func (f *fixture) dead(label string, access ...[]byte) {
	f.t.Helper()
	agent := f.as("wallet_agent")
	for i, digest := range access {
		var balance string
		if err := agent.QueryRow(f.t.Context(), "SELECT balance FROM app.agent_balance($1)", digest).Scan(&balance); code(err) != "AG001" {
			f.t.Fatalf("%s: token %d still answers: %q, %v", label, i, balance, err)
		}
		if err := agent.QueryRow(f.t.Context(), "SELECT handle FROM app.agent_identity($1)", digest).Scan(&balance); err != pgx.ErrNoRows {
			f.t.Fatalf("%s: token %d still has an owner: %q, %v", label, i, balance, err)
		}
	}
}

func (f *fixture) listed(want int) {
	f.t.Helper()
	var got int
	must(f.t, f.as("wallet_app").QueryRow(f.t.Context(), "SELECT count(*) FROM app.agent_connections WHERE user_id=$1", gia).Scan(&got))
	if got != want {
		f.t.Fatalf("expected %d connections on the page, got %d", want, got)
	}
}

// One connection from the consent to the last day.
func TestOAUTH01OneConnection(t *testing.T) {
	f := setup(t)
	f.story()
	first := f.signIn(gia, true)
	if handle, canPrepare, err := f.use(first.access); err != nil || handle != "gia" || !canPrepare {
		t.Fatalf("expected gia with both rights, got %q, %v, %v", handle, canPrepare, err)
	}
	var balance string
	must(t, f.as("wallet_agent").QueryRow(t.Context(), "SELECT balance FROM app.agent_balance($1)", first.access).Scan(&balance))
	if balance != "770000" {
		t.Fatalf("expected the 770000 of the worked example, got %s", balance)
	}
	f.expect("what the page lists", `SELECT count(*)=1 AND bool_and(name='Claude Code' AND can_prepare AND last_used_at IS NOT NULL
        AND expires_at-created_at BETWEEN interval '30 days'-interval '1 second' AND interval '30 days'+interval '1 second') FROM app.agent_connections`)
	f.expect("15 minutes", `SELECT access_expires_at-now() BETWEEN interval '14 minutes' AND interval '15 minutes' FROM app.agent_grants`)

	// A request that is under way keeps its token when another one renews it.
	second, third := first.next(), first.next()
	f.refreshes("the first renewal", "refreshed", first, second)
	f.alive("the new token", second.access)
	f.alive("the token before it", first.access)
	f.refreshes("the second renewal", "refreshed", second, third)
	f.alive("the newest token", third.access)
	f.dead("two renewals ago", first.access)
	f.expect("still one row, with the same end", `SELECT count(*)=1 AND bool_and(expires_at-created_at < interval '30 days'+interval '1 second') FROM app.agent_grants`)

	f.exec("UPDATE app.agent_grants SET access_expires_at=clock_timestamp()")
	f.dead("after 15 minutes", third.access)
	fourth := third.next()
	f.refreshes("after 15 minutes", "refreshed", third, fourth)
	f.alive("renewed", fourth.access)
	f.exec("UPDATE app.agent_grants SET expires_at=clock_timestamp()")
	f.dead("after 30 days", third.access, fourth.access)
	f.refreshes("after 30 days", "unknown", fourth, fourth.next())
	f.listed(0)
}

// Renewing moves no end, even in the last minutes of a connection.
func TestOAUTH01NoLongerThanGranted(t *testing.T) {
	f := setup(t)
	k := f.signIn(gia, false)
	f.exec("UPDATE app.agent_grants SET expires_at=clock_timestamp()+interval '2 minutes'")
	next := k.next()
	f.refreshes("near the end", "refreshed", k, next)
	f.expect("the end stays", "SELECT expires_at < clock_timestamp()+interval '2 minutes' FROM app.agent_grants")
	f.exec("UPDATE app.agent_grants SET expires_at=clock_timestamp()")
	f.dead("its token ends with it", next.access)
}

// A code is good for one try, by the client, the address and the verifier it was
// made for. A wrong try spends it, because somebody else holds it.
func TestOAUTH01Codes(t *testing.T) {
	type try struct {
		client, redirect string
		challenge        []byte
	}
	for name, change := range map[string]func(*try){
		"another client":   func(w *try) { w.client = "https://claude.ai/oauth/mcp-oauth-client-metadata" },
		"another port":     func(w *try) { w.redirect = "http://localhost:48550/callback" },
		"another verifier": func(w *try) { w.challenge = random() },
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			value, challenge := f.approved(gia, true)
			w := try{claudeCode, callback, challenge}
			change(&w)
			thief := keys{random(), random(), random()}
			got, err := redeem(t.Context(), f.as("wallet_app"), value, w.client, w.redirect, w.challenge, thief)
			if err != nil || got != "mismatch" {
				t.Fatalf("expected mismatch, got %q, %v", got, err)
			}
			f.dead("the thief", thief.access)
			owner := keys{random(), random(), random()}
			f.redeems("the spent code", "reused", value, challenge, owner)
			f.dead("after the wrong try", owner.access)
			f.expect("no connection", "SELECT count(*)=0 FROM app.agent_grants")
		})
	}
	t.Run("twice", func(t *testing.T) {
		f := setup(t)
		value, challenge := f.approved(gia, true)
		first, second := keys{random(), random(), random()}, keys{random(), random(), random()}
		f.redeems("first", "granted", value, challenge, first)
		f.alive("first", first.access)
		f.redeems("second", "reused", value, challenge, second)
		f.dead("both, because nobody knows who is the thief", first.access, second.access)
		f.refreshes("no way back", "unknown", first, first.next())
	})
	t.Run("late", func(t *testing.T) {
		f := setup(t)
		value, challenge := f.approved(gia, true)
		f.expect("one minute", "SELECT expires_at-now() BETWEEN interval '50 seconds' AND interval '60 seconds' FROM app.agent_codes")
		f.exec("UPDATE app.agent_codes SET expires_at=clock_timestamp()")
		k := keys{random(), random(), random()}
		f.redeems("after a minute", "expired", value, challenge, k)
		f.dead("late", k.access)
	})
	t.Run("unknown", func(t *testing.T) {
		f := setup(t)
		f.redeems("a guess", "unknown", random(), random(), keys{random(), random(), random()})
	})
	for name, end := range map[string]string{
		"password changed":      "SELECT app.change_password($1,1,'other',sha256('new session'))",
		"signed out everywhere": "SELECT app.end_sessions($1,1)",
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			value, challenge := f.approved(gia, true)
			f.exec(end, f.session(gia))
			k := keys{random(), random(), random()}
			f.redeems(name, "expired", value, challenge, k)
			f.dead(name, k.access)
		})
	}
}

// Only a live session with the version of its password check gives a code.
func TestOAUTH01NeedsSession(t *testing.T) {
	f := setup(t)
	app := f.as("wallet_app")
	live := f.session(gia)
	for label, try := range map[string]struct {
		session []byte
		version int
	}{"no session": {random(), 1}, "an older password": {live, 2}} {
		if ok, err := approve(t.Context(), app, try.session, try.version, random(), random(), true); err != nil || ok {
			t.Fatalf("%s: expected no code, got %v, %v", label, ok, err)
		}
	}
	f.expect("nothing stored", "SELECT count(*)=0 FROM app.agent_codes")
}

// The answer to a renewal can get lost. The assistant then has only the old
// token and may use it again, as long as nobody has used the new one.
func TestOAUTH01LostAnswer(t *testing.T) {
	f := setup(t)
	first := f.signIn(gia, true)
	f.use(first.access)
	lost, again := first.next(), first.next()
	f.refreshes("the answer gets lost", "refreshed", first, lost)
	f.refreshes("the same token again", "refreshed", first, again)
	f.dead("what got lost", lost.access)
	f.alive("the repeated answer", again.access)
	later := again.next()
	f.refreshes("the connection goes on", "refreshed", again, later)
	f.alive("later", later.access)
	// Whoever found the lost answer ends the connection by using it.
	f.refreshes("the lost token", "reused", lost, lost.next())
	f.dead("after the lost token", again.access, later.access)
	f.listed(0)
}

// Two holders of one token cannot both go on. The second use ends the
// connection, and the ending must survive the refusal.
func TestOAUTH01StolenToken(t *testing.T) {
	for name, proof := range map[string]func(f *fixture, k keys) keys{
		"the new access token was used": func(f *fixture, k keys) keys {
			if _, _, err := f.use(k.access); err != nil {
				f.t.Fatal(err)
			}
			return k
		},
		"the new refresh token was used": func(f *fixture, k keys) keys {
			next := k.next()
			f.refreshes("the thief goes on", "refreshed", k, next)
			return next
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			first := f.signIn(gia, true)
			second := first.next()
			f.refreshes("one of the two", "refreshed", first, second)
			newest := proof(f, second)
			late := first.next()
			f.refreshes("the other one", "reused", first, late)
			f.dead("everybody", first.access, second.access, newest.access, late.access)
			f.refreshes("the newest token", "unknown", newest, newest.next())
			f.listed(0)
		})
	}
	t.Run("only half of a token", func(t *testing.T) {
		f := setup(t)
		k := f.signIn(gia, true)
		f.refreshes("another family", "unknown", keys{random(), k.refresh, nil}, k.next())
		f.alive("untouched", k.access)
	})
}

// Whatever ends a connection ends all of it. A renewal must not bring it back,
// for example by taking over the new version of the user.
func TestOAUTH01Ended(t *testing.T) {
	for name, end := range map[string]string{
		"disconnected":          "SELECT app.revoke_agent_token($1,(SELECT id FROM app.agent_grants))",
		"password changed":      "SELECT app.change_password($1,1,'other',sha256('new session'))",
		"signed out everywhere": "SELECT app.end_sessions($1,1)",
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			first := f.signIn(gia, true)
			second := first.next()
			f.refreshes("control", "refreshed", first, second)
			f.alive("control", second.access)
			f.exec(end, f.session(gia))
			f.dead(name, first.access, second.access)
			revived := second.next()
			f.refreshes(name, "unknown", second, revived)
			f.refreshes(name+", the token before", "unknown", first, first.next())
			f.dead("after trying to renew", second.access, revived.access)
			f.listed(0)
		})
	}
	t.Run("somebody else disconnects", func(t *testing.T) {
		f := setup(t)
		k := f.signIn(gia, true)
		f.exec("SELECT app.revoke_agent_token($1,(SELECT id FROM app.agent_grants))", f.session(hoa))
		f.alive("not theirs", k.access)
	})
	t.Run("an ordinary sign-out keeps it", func(t *testing.T) {
		f := setup(t)
		k := f.signIn(gia, true)
		f.exec("DELETE FROM app.sessions WHERE user_id=$1", gia)
		f.alive("still connected", k.access)
		f.refreshes("still connected", "refreshed", k, k.next())
	})
}

// The database refuses to prepare, not only the list of tools.
func TestOAUTH01ReadOnly(t *testing.T) {
	f := setup(t)
	agent := f.as("wallet_agent")
	reader, both := f.signIn(gia, false), f.signIn(gia, true)
	pasted, _ := f.connect(gia)
	if _, canPrepare, err := f.use(reader.access); err != nil || canPrepare {
		t.Fatalf("expected a reader, got %v, %v", canPrepare, err)
	}
	calls := map[string]string{
		"prepare":    "SELECT outcome FROM app.agent_prepare($1,ARRAY['hoa'],ARRAY[100000]::bigint[])",
		"recipients": "SELECT count(*)::text FROM app.agent_recipients($1,'hoa')",
		"status":     "SELECT count(*)::text FROM app.agent_intent($1,gen_random_uuid())",
	}
	var value string
	for name, sql := range calls {
		refused(t, name+" as a reader", agent.QueryRow(t.Context(), sql, reader.access).Scan(&value), "AG004")
	}
	f.expect("nothing prepared", "SELECT count(*)=0 FROM app.intents")
	for name, sql := range calls {
		for label, digest := range map[string][]byte{"signed in with both rights": both.access, "a pasted token": pasted} {
			if err := agent.QueryRow(t.Context(), sql, digest).Scan(&value); err != nil {
				t.Fatalf("%s, %s: %v", name, label, err)
			}
		}
	}
	f.expect("prepared by the name on the consent page or of the token", "SELECT bool_and(prepared_by IN ('Claude Code','Claude')) FROM app.intents")
	for _, sql := range []string{
		"SELECT balance FROM app.agent_balance($1)", "SELECT label FROM app.agent_summary($1,'2026-11-01','2026-12-31','UTC','none')",
		"SELECT id::text FROM app.agent_transactions($1,NULL,NULL,NULL,NULL,NULL,20) LIMIT 1",
	} {
		if err := agent.QueryRow(t.Context(), sql, reader.access).Scan(&value); err != nil {
			t.Fatalf("a reader reads: %v", err)
		}
	}
	// A renewal keeps the rights as they were given.
	next := reader.next()
	f.refreshes("the reader", "refreshed", reader, next)
	refused(t, "a renewed reader", agent.QueryRow(t.Context(), calls["prepare"], next.access).Scan(&value), "AG004")
}

// Both kinds of connection share the five places.
func TestOAUTH01FivePlaces(t *testing.T) {
	f := setup(t)
	for range 3 {
		f.connect(gia)
	}
	early, challenge := f.approved(gia, true)
	f.signIn(gia, true)
	last := f.signIn(gia, false)
	f.listed(5)
	_, err := approve(t.Context(), f.as("wallet_app"), f.session(gia), 1, random(), random(), true)
	refused(t, "a sixth consent", err, "AG002")
	var id string
	err = f.as("wallet_app").QueryRow(t.Context(), "SELECT id::text FROM app.create_agent_token($1,1,$2,'Claude')", f.session(gia), random()).Scan(&id)
	refused(t, "a sixth token", err, "AG002")
	k := keys{random(), random(), random()}
	f.redeems("a code from when there was a place", "too_many", early, challenge, k)
	f.dead("the sixth", k.access)
	f.alive("the fifth", last.access)

	// Ended connections neither count nor pile up, and neither do old codes.
	f.exec("UPDATE app.agent_grants SET expires_at=clock_timestamp()")
	f.exec("UPDATE app.agent_codes SET expires_at=clock_timestamp()-interval '1 day'")
	f.signIn(gia, true)
	f.expect("one connection and one code are stored", "SELECT (SELECT count(*) FROM app.agent_grants)=1 AND (SELECT count(*) FROM app.agent_codes)=1")
	k = f.signIn(gia, true)
	for range 30 {
		next := k.next()
		f.refreshes("a long life", "refreshed", k, next)
		k = next
	}
	f.expect("a renewal adds no row", "SELECT count(*)=2 FROM app.agent_grants")
}

// Two calls at the same moment have one order.
func TestOAUTH01Races(t *testing.T) {
	ctx := t.Context()
	// both starts the first call, lets the second one wait for it, and commits.
	both := func(f *fixture, first func(querier) error, second func(context.Context, querier) (string, error)) string {
		t.Helper()
		a, b := f.as("wallet_app"), f.as("wallet_app")
		tx, err := a.Begin(ctx)
		must(t, err)
		must(t, first(tx))
		waits, result := f.background(b, func(ctx context.Context) (string, error) { return second(ctx, b) })
		waits("the second call")
		must(t, tx.Commit(ctx))
		got, err := result()
		must(t, err)
		return got
	}
	want := func(t *testing.T, label, got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("%s: expected %s, got %q", label, want, got)
		}
	}
	t.Run("one code twice", func(t *testing.T) {
		f := setup(t)
		value, challenge := f.approved(gia, true)
		one, two := keys{random(), random(), random()}, keys{random(), random(), random()}
		got := both(f, func(q querier) error {
			_, err := redeem(ctx, q, value, claudeCode, callback, challenge, one)
			return err
		}, func(ctx context.Context, q querier) (string, error) {
			return redeem(ctx, q, value, claudeCode, callback, challenge, two)
		})
		want(t, "the second", got, "reused")
		f.dead("nobody goes on", one.access, two.access)
	})
	t.Run("one refresh token twice", func(t *testing.T) {
		f := setup(t)
		k := f.signIn(gia, true)
		one, two := k.next(), k.next()
		got := both(f, func(q querier) error { _, err := refresh(ctx, q, k, one); return err },
			func(ctx context.Context, q querier) (string, error) { return refresh(ctx, q, k, two) })
		want(t, "the second", got, "refreshed")
		f.dead("the first answer", one.access)
		f.alive("the second answer", two.access)
	})
	t.Run("renewing while the user disconnects", func(t *testing.T) {
		f := setup(t)
		k := f.signIn(gia, true)
		next, session := k.next(), f.session(gia)
		got := both(f, func(q querier) error {
			_, err := q.Exec(ctx, "SELECT app.revoke_agent_token($1,(SELECT id FROM app.agent_connections))", session)
			return err
		}, func(ctx context.Context, q querier) (string, error) { return refresh(ctx, q, k, next) })
		want(t, "the renewal", got, "unknown")
		f.dead("not revived", k.access, next.access)
	})
	t.Run("disconnecting while it renews", func(t *testing.T) {
		f := setup(t)
		k := f.signIn(gia, true)
		next, session := k.next(), f.session(gia)
		both(f, func(q querier) error { _, err := refresh(ctx, q, k, next); return err },
			func(ctx context.Context, q querier) (string, error) {
				_, err := q.Exec(ctx, "SELECT app.revoke_agent_token($1,(SELECT id FROM app.agent_connections))", session)
				return "", err
			})
		f.dead("ended", k.access, next.access)
	})
	t.Run("the last place", func(t *testing.T) {
		f := setup(t)
		for range 4 {
			f.connect(gia)
		}
		one, oneChallenge := f.approved(gia, true)
		two, twoChallenge := f.approved(gia, true)
		a, b := keys{random(), random(), random()}, keys{random(), random(), random()}
		got := both(f, func(q querier) error {
			_, err := redeem(ctx, q, one, claudeCode, callback, oneChallenge, a)
			return err
		}, func(ctx context.Context, q querier) (string, error) {
			return redeem(ctx, q, two, claudeCode, callback, twoChallenge, b)
		})
		want(t, "the second", got, "too_many")
		f.alive("the first", a.access)
		f.dead("the second", b.access)
	})
	// The order does not matter here: the connection keeps the version it was made with.
	t.Run("renewing while the password changes", func(t *testing.T) {
		f := setup(t)
		k := f.signIn(gia, true)
		next := k.next()
		tx, err := f.as("wallet_app").Begin(ctx)
		must(t, err)
		_, err = tx.Exec(ctx, "SELECT app.change_password($1,1,'other',$2)", f.session(gia), random())
		must(t, err)
		b := f.as("wallet_app")
		done := make(chan error, 1)
		go func() { _, err := refresh(ctx, b, k, next); done <- err }()
		must(t, tx.Commit(ctx))
		must(t, <-done)
		f.dead("after the change", k.access, next.access)
		f.refreshes("after the change", "unknown", next, next.next())
	})
}

// Neither login reads a secret or writes a row by itself, and the assistant
// cannot give itself a connection.
func TestOAUTH01Roles(t *testing.T) {
	f := setup(t)
	k := f.signIn(gia, false)
	for role, statements := range map[string][]string{
		"wallet_agent": {
			"SELECT 1 FROM app.agent_grants", "SELECT 1 FROM app.agent_codes", "UPDATE app.agent_grants SET can_prepare=true",
			"SELECT app.approve_grant('\\x00',1,'\\x00','a','a','a','\\x00',true)",
			"SELECT app.redeem_code('\\x00','a','a','\\x00','\\x00','\\x00','\\x00')", "SELECT app.refresh_grant('a','\\x00','\\x00','\\x00','\\x00')",
		},
		"wallet_app": {
			"SELECT access_digest FROM app.agent_grants", "SELECT code_digest FROM app.agent_codes", "UPDATE app.agent_grants SET can_prepare=true",
			"DELETE FROM app.agent_grants", "INSERT INTO app.agent_codes DEFAULT VALUES",
		},
	} {
		c := f.as(role)
		for _, sql := range statements {
			_, err := c.Exec(t.Context(), sql)
			refused(t, role+": "+sql, err, "42501")
		}
	}
	f.expect("a fixed search path", `SELECT count(*)=3 AND bool_and(prosecdef AND 'search_path=pg_catalog, pg_temp'=ANY(proconfig))
        FROM pg_proc WHERE pronamespace='app'::regnamespace AND proname IN ('approve_grant','redeem_code','refresh_grant')`)
	f.expect("the list has no digest", `SELECT count(*)=0 FROM information_schema.columns
        WHERE table_schema='app' AND table_name='agent_connections' AND data_type='bytea'`)
	f.alive("control", k.access)
}
