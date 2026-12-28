// nexxo-fp: f06ed468
package agent_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// AGENT-01: the role behind /mcp can read, find a recipient, prepare an intent and do nothing
// else. The lists come from the catalog, so a later table is covered as well.
func TestAGENT01OnlySevenFunctions(t *testing.T) {
	f := setup(t)
	names := func(sql string) []string {
		t.Helper()
		rows, err := f.db.Query(t.Context(), sql)
		must(t, err)
		found, err := pgx.CollectRows(rows, pgx.RowTo[string])
		must(t, err)
		return found
	}
	got := names(`SELECT proname::text FROM pg_proc WHERE pronamespace='app'::regnamespace
        AND has_function_privilege('wallet_agent',oid,'EXECUTE') ORDER BY 1`)
	want := []string{"agent_balance", "agent_identity", "agent_intent", "agent_prepare", "agent_recipients", "agent_summary", "agent_transactions"}
	if !slices.Equal(got, want) {
		t.Fatalf("expected wallet_agent to run %v, got %v", want, got)
	}
	if extra := names(`SELECT c.oid::regclass::text FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
        WHERE n.nspname IN ('app','migration') AND c.relkind IN ('r','v','m','p')
        AND (has_table_privilege('wallet_agent',c.oid,'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER')
          OR has_any_column_privilege('wallet_agent',c.oid,'SELECT,INSERT,UPDATE,REFERENCES'))`); len(extra) != 0 {
		t.Fatalf("wallet_agent has a right on %v", extra)
	}
	f.expect("a plain role without memberships or CREATE", `SELECT NOT rolsuper AND NOT rolcreaterole AND NOT rolcreatedb AND NOT rolbypassrls
        AND NOT EXISTS (SELECT FROM pg_auth_members WHERE member=r.oid)
        AND NOT has_schema_privilege(r.oid,'app','CREATE') AND NOT has_schema_privilege(r.oid,'public','CREATE')
        AND NOT has_database_privilege(r.oid,current_database(),'CREATE') FROM pg_roles r WHERE rolname='wallet_agent'`)
	// Every function runs as its owner, so an open search path would be a way in.
	f.expect("a fixed search path on every new function", `SELECT count(*)=9 AND bool_and(prosecdef AND 'search_path=pg_catalog, pg_temp'=ANY(proconfig))
        FROM pg_proc WHERE pronamespace='app'::regnamespace AND proname LIKE '%agent_%'`)

	// The catalog says so. Now try it.
	f.exec("INSERT INTO app.transfer_pins(user_id,pin_phc,version,tries) VALUES($1,'unused',1,0)", gia)
	agent := f.as("wallet_agent")
	digest, _ := f.connect(gia)
	for _, sql := range []string{
		"SELECT app.send('" + gia + "',gen_random_uuid(),'hoa',1,1)",
		"SELECT app.send_batch('" + gia + "',gen_random_uuid(),ARRAY['hoa'],ARRAY[1]::bigint[],1)",
		"SELECT app.set_pin('\\x00',1,'x')", "SELECT app.stop_writes('integrity')",
		"SELECT balance FROM app.wallets", "SELECT 1 FROM app.journal", "SELECT handle FROM app.users",
		"SELECT 1 FROM app.agent_tokens", "DELETE FROM app.sessions", "SELECT k FROM app.intents", "UPDATE app.intents SET expires_at=now()+interval '1 day'",
		"SELECT app.claim_intent('" + gia + "',gen_random_uuid(),ARRAY['hoa'],ARRAY[1]::bigint[])", "SELECT app.dismiss_intent('" + gia + "',gen_random_uuid())",
		"SET ROLE wallet_app", "SET ROLE wallet_owner",
	} {
		_, err := agent.Exec(t.Context(), sql)
		refused(t, sql, err, "42501")
	}
	f.expect("no payment", "SELECT count(*)=0 FROM app.decisions WHERE kind='send'")
	var balance string
	must(t, agent.QueryRow(t.Context(), "SELECT balance FROM app.agent_balance($1)", digest).Scan(&balance))
	if balance != "1000000" {
		t.Fatalf("control: the allowed function should answer 1000000, got %s", balance)
	}
}

func (f *fixture) expect(label, sql string, args ...any) {
	f.t.Helper()
	var ok bool
	must(f.t, f.db.QueryRow(f.t.Context(), sql, args...).Scan(&ok))
	if !ok {
		f.t.Fatalf("failed database observation: %s", label)
	}
}

// The wallet can list a connection but never read what would let it be used.
func TestAGENT01WalletRole(t *testing.T) {
	f := setup(t)
	f.connect(gia)
	app := f.as("wallet_app")
	for _, sql := range []string{
		"SELECT token_digest FROM app.agent_tokens", "UPDATE app.agent_tokens SET expires_at=expires_at", "DELETE FROM app.agent_tokens",
		"INSERT INTO app.agent_tokens(user_id,token_digest,name,auth_version) SELECT id,sha256('x'),'x',1 FROM app.users WHERE handle='hoa'",
	} {
		_, err := app.Exec(t.Context(), sql)
		refused(t, sql, err, "42501")
	}
	var names string
	must(t, app.QueryRow(t.Context(), "SELECT string_agg(name,',') FROM app.agent_connections WHERE user_id=$1", gia).Scan(&names))
	if names != "Claude" {
		t.Fatalf("expected the wallet to list Claude, got %q", names)
	}
	f.expect("the list has no digest", `SELECT count(*)=0 FROM information_schema.columns
        WHERE table_schema='app' AND table_name='agent_connections' AND data_type='bytea'`)
}

// AGENT-01: a dead token reads nothing, through any of the four functions.
func TestAGENT01DeadTokens(t *testing.T) {
	kill := map[string]func(f *fixture, digest []byte, id string){
		"unknown": func(_ *fixture, digest []byte, _ string) { copy(digest, random()) },
		"expired": func(f *fixture, _ []byte, id string) {
			f.exec("UPDATE app.agent_tokens SET expires_at=clock_timestamp() WHERE id=$1", id)
		},
		"revoked": func(f *fixture, _ []byte, id string) {
			f.exec("SELECT app.revoke_agent_token($1,$2)", f.session(gia), id)
		},
		"password_changed": func(f *fixture, _ []byte, _ string) {
			f.exec("SELECT app.change_password($1,1,'other',$2)", f.session(gia), random())
		},
		"signed_out_everywhere": func(f *fixture, _ []byte, _ string) {
			f.exec("SELECT app.end_sessions($1,1)", f.session(gia))
		},
	}
	for name, change := range kill {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.story()
			digest, id := f.connect(gia)
			agent := f.as("wallet_agent")
			calls := map[string]string{
				"balance":      "SELECT balance FROM app.agent_balance($1)",
				"transactions": "SELECT id::text FROM app.agent_transactions($1,NULL,NULL,NULL,NULL,NULL,20) LIMIT 1",
				"summary":      "SELECT label FROM app.agent_summary($1,'2026-11-01','2026-12-31','UTC','none')",
			}
			var value string
			for call, sql := range calls {
				if err := agent.QueryRow(t.Context(), sql, digest).Scan(&value); err != nil {
					t.Fatalf("control: %s with a live token: %v", call, err)
				}
			}
			must(t, agent.QueryRow(t.Context(), "SELECT handle FROM app.agent_identity($1)", digest).Scan(&value))
			change(f, digest, id)
			for call, sql := range calls {
				refused(t, call, agent.QueryRow(t.Context(), sql, digest).Scan(&value), "AG001")
			}
			if err := agent.QueryRow(t.Context(), "SELECT handle FROM app.agent_identity($1)", digest).Scan(&value); err != pgx.ErrNoRows {
				t.Fatalf("identity: expected no row, got %q, %v", value, err)
			}
		})
	}
	t.Run("ordinary_sign_out_keeps_it", func(t *testing.T) {
		f := setup(t)
		digest, _ := f.connect(gia)
		f.exec("DELETE FROM app.sessions WHERE user_id=$1", gia)
		var handle string
		must(t, f.as("wallet_agent").QueryRow(t.Context(), "SELECT handle FROM app.agent_identity($1)", digest).Scan(&handle))
		if handle != "gia" {
			t.Fatalf("expected gia, got %s", handle)
		}
	})
}

// AGENT-01: only a live session of the current version creates a token, and
// only the owner ends one.
func TestAGENT01CreateAndRevoke(t *testing.T) {
	f := setup(t)
	app := f.as("wallet_app")
	create := func(session []byte, version int, name string) (id string, err error) {
		err = app.QueryRow(t.Context(), "SELECT id::text FROM app.create_agent_token($1,$2,$3,$4)", session, version, random(), name).Scan(&id)
		return id, err
	}
	live := f.session(gia)
	if _, err := create(random(), 1, "Claude"); err != pgx.ErrNoRows {
		t.Fatalf("no session: expected no row, got %v", err)
	}
	if _, err := create(live, 2, "Claude"); err != pgx.ErrNoRows {
		t.Fatalf("other version: expected no row, got %v", err)
	}
	for _, name := range []string{"", "12345678901234567890123456789012345678901"} {
		_, err := create(live, 1, name)
		refused(t, "a name of the wrong length", err, "23514")
	}
	var ids []string
	for range 5 {
		id, err := create(live, 1, "Claude")
		must(t, err)
		ids = append(ids, id)
	}
	f.expect("30 days", `SELECT bool_and(expires_at-created_at BETWEEN interval '30 days' - interval '1 second' AND interval '30 days' + interval '1 second')
        FROM app.agent_tokens`)
	_, err := create(live, 1, "Claude")
	refused(t, "a sixth token", err, "AG002")

	revoke := func(session []byte, id string) (ok bool) {
		must(t, app.QueryRow(t.Context(), "SELECT app.revoke_agent_token($1,$2)", session, id).Scan(&ok))
		return ok
	}
	if revoke(random(), ids[0]) {
		t.Fatal("a token was revoked without a session")
	}
	// Somebody else's session is valid, but the token is not theirs.
	revoke(f.session(hoa), ids[0])
	f.expect("still five", "SELECT count(*)=5 FROM app.agent_tokens")
	if !revoke(live, ids[0]) || !revoke(live, ids[0]) {
		t.Fatal("the owner could not revoke, or not repeat it")
	}
	f.expect("four", "SELECT count(*)=4 FROM app.agent_tokens")

	// Dead tokens neither count nor pile up.
	f.exec("UPDATE app.agent_tokens SET expires_at=clock_timestamp()")
	_, err = create(live, 1, "Claude")
	must(t, err)
	f.expect("only the live one is stored", "SELECT count(*)=1 FROM app.agent_tokens")
}

// Two devices ask for the fifth token. The second one asks before the first has
// committed, so it must wait and then see that no place is left.
func TestAGENT01ParallelCreate(t *testing.T) {
	f := setup(t)
	for range 4 {
		f.connect(gia)
	}
	create := func(q interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}, session []byte) error {
		var id string
		return q.QueryRow(t.Context(), "SELECT id::text FROM app.create_agent_token($1,1,$2,'Claude')", session, random()).Scan(&id)
	}
	first, second := f.as("wallet_app"), f.as("wallet_app")
	sessions := [][]byte{f.session(gia), f.session(gia)}
	tx, err := first.Begin(t.Context())
	must(t, err)
	must(t, create(tx, sessions[0]))
	answer := make(chan error, 1)
	go func() { answer <- create(second, sessions[1]) }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting bool
		must(t, f.db.QueryRow(t.Context(), "SELECT cardinality(pg_blocking_pids($1))>0", int(second.PgConn().PID())).Scan(&waiting))
		if waiting {
			break
		}
		if len(answer) > 0 || time.Now().After(deadline) {
			t.Fatal("the second device did not wait for the first")
		}
	}
	must(t, tx.Commit(t.Context()))
	refused(t, "the sixth token", <-answer, "AG002")
	f.expect("five", "SELECT count(*)=5 FROM app.agent_tokens")
}

// The user sees whether a connection is in use. At most one write a minute.
func TestAGENT01LastUse(t *testing.T) {
	f := setup(t)
	digest, _ := f.connect(gia)
	agent := f.as("wallet_agent")
	use := func() {
		_, err := agent.Exec(t.Context(), "SELECT app.agent_identity($1)", digest)
		must(t, err)
	}
	f.expect("never used", "SELECT last_used_at IS NULL FROM app.agent_connections")
	use()
	f.expect("used now", "SELECT last_used_at > clock_timestamp()-interval '10 seconds' FROM app.agent_connections")
	f.exec("UPDATE app.agent_tokens SET last_used_at=clock_timestamp()-interval '30 seconds'")
	use()
	f.expect("not written again within a minute", "SELECT last_used_at < clock_timestamp()-interval '20 seconds' FROM app.agent_connections")
	f.exec("UPDATE app.agent_tokens SET last_used_at=clock_timestamp()-interval '61 seconds'")
	use()
	f.expect("written after a minute", "SELECT last_used_at > clock_timestamp()-interval '10 seconds' FROM app.agent_connections")
}
