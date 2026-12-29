// nexxo-fp: 526e1492
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"nexxo.local/wallet/internal/edge"
)

// Check the effective login and required objects without reading user data.
// The runtime role may only read the migration version. A newer version is
// accepted so the previous image can run after a compatible migration.
const runtimeSQL = `
SELECT current_user = 'wallet_app' AND session_user = current_user
   AND NOT (SELECT rolsuper FROM pg_catalog.pg_roles WHERE rolname = current_user)
   -- Any membership could hide rights behind SET ROLE.
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_auth_members WHERE member = current_user::regrole)
   AND NOT has_database_privilege(current_database(), 'CREATE')
   AND NOT has_schema_privilege('app', 'CREATE')
   AND NOT has_schema_privilege('public', 'CREATE')
   AND NOT has_schema_privilege('migration', 'CREATE')
   AND NOT EXISTS (
       -- Views count: an updatable view writes to the ledger behind it.
       SELECT FROM unnest(ARRAY['app.decisions', 'app.accounts', 'app.journal',
           'app.postings', 'app.receipts', 'app.wallets', 'app.write_stops', 'app.live_sessions', 'app.transfer_pins',
           'app.busy_wallets', 'app.balance_shards', 'app.batches', 'app.batch_lines', 'app.batch_receipts',
           'app.agent_tokens', 'app.live_agent_tokens', 'app.agent_connections',
           'app.agent_grants', 'app.agent_codes', 'app.live_agent_grants', 'app.live_agent_access',
           'app.intents', 'app.intent_lines', 'app.intent_states', 'app.wallet_intents',
           'migration.goose_db_version']) AS t(name)
       WHERE has_any_column_privilege(name, 'INSERT,UPDATE') OR has_table_privilege(name, 'DELETE,TRUNCATE,TRIGGER')
   )
   AND NOT has_any_column_privilege('app.users', 'UPDATE')
   AND NOT has_table_privilege('app.users', 'DELETE,TRUNCATE,TRIGGER')
   AND NOT has_any_column_privilege('app.sessions', 'UPDATE')
   AND NOT has_table_privilege('app.sessions', 'TRUNCATE,TRIGGER')
   AND has_table_privilege('app.users', 'SELECT')
   AND has_table_privilege('app.users', 'INSERT')
   AND has_table_privilege('app.sessions', 'SELECT')
   AND has_table_privilege('app.sessions', 'DELETE')
   AND has_column_privilege('app.sessions', 'token_digest', 'INSERT')
   AND has_column_privilege('app.sessions', 'user_id', 'INSERT')
   AND has_table_privilege('app.journal', 'SELECT')
   AND has_table_privilege('app.postings', 'SELECT')
   AND has_table_privilege('app.receipts', 'SELECT')
   AND has_table_privilege('app.wallets', 'SELECT')
   AND has_function_privilege('app.send(uuid,uuid,text,bigint,integer)', 'EXECUTE')
   AND has_table_privilege('app.batch_receipts', 'SELECT')
   AND has_function_privilege('app.send_batch(uuid,uuid,text[],bigint[],integer)', 'EXECUTE')
   AND has_table_privilege('app.live_sessions', 'SELECT')
   AND has_column_privilege('app.sessions', 'auth_version', 'INSERT')
   AND has_function_privilege('app.touch_session(bytea)', 'EXECUTE')
   AND has_function_privilege('app.end_sessions(bytea,integer)', 'EXECUTE')
   AND has_function_privilege('app.change_password(bytea,integer,text,bytea)', 'EXECUTE')
   AND has_table_privilege('app.transfer_pins', 'SELECT')
   AND has_function_privilege('app.set_pin(bytea,integer,text)', 'EXECUTE')
   AND has_function_privilege('app.reserve_pin_try(uuid)', 'EXECUTE')
   AND has_function_privilege('app.clear_pin_tries(uuid,integer,integer)', 'EXECUTE')
   AND has_table_privilege('app.agent_connections', 'SELECT')
   AND has_function_privilege('app.create_agent_token(bytea,integer,bytea,text)', 'EXECUTE')
   AND has_function_privilege('app.revoke_agent_token(bytea,uuid)', 'EXECUTE')
   AND has_function_privilege('app.approve_grant(bytea,integer,bytea,text,text,text,bytea,boolean)', 'EXECUTE')
   AND has_function_privilege('app.redeem_code(bytea,text,text,bytea,bytea,bytea,bytea)', 'EXECUTE')
   AND has_function_privilege('app.refresh_grant(text,bytea,bytea,bytea,bytea)', 'EXECUTE')
   AND has_table_privilege('app.wallet_intents', 'SELECT')
   AND has_function_privilege('app.claim_intent(uuid,uuid,text[],bigint[])', 'EXECUTE')
   AND has_function_privilege('app.dismiss_intent(uuid,uuid)', 'EXECUTE')
   AND has_table_privilege('app.write_stops', 'SELECT')
   AND has_function_privilege('app.stop_writes(text)', 'EXECUTE')
   AND EXISTS (
       SELECT FROM pg_catalog.pg_trigger
       WHERE tgrelid = 'app.users'::regclass AND tgname = 'provision_wallet'
         AND tgfoid = 'app.provision_wallet()'::regprocedure AND tgenabled IN ('O','A')
   )
   -- Without it, transfers post while balances stand still.
   AND EXISTS (
       SELECT FROM pg_catalog.pg_trigger
       WHERE tgrelid = 'app.decisions'::regclass AND tgname = 'apply_posting'
         AND tgfoid = 'app.apply_posting()'::regprocedure AND tgenabled IN ('O','A')
   )
   -- Without it, a payment could skip the check of a prepared transfer.
   AND (
       SELECT count(*) = 2 FROM pg_catalog.pg_trigger
       WHERE tgrelid IN ('app.decisions'::regclass, 'app.batches'::regclass) AND tgname = 'require_claim'
         AND tgfoid = 'app.require_claim()'::regprocedure AND tgenabled IN ('O','A')
   )
   AND (SELECT max(version_id) >= 16 FROM migration.goose_db_version WHERE is_applied)`

// errIncompatible means the database answered but its schema, version or
// privileges are unsafe. Any other failure means it could not be asked.
var errIncompatible = errors.New("wallet database is incompatible")

// Validate each checkout, including idle connections opened before a trigger
// or grant changed. A failing readiness probe alone cannot stop direct writes.
func checkRuntime(ctx context.Context, conn *pgx.Conn) (bool, error) {
	var ok bool
	err := conn.QueryRow(ctx, runtimeSQL).Scan(&ok)
	var rejected *pgconn.PgError
	// Class 42 covers missing objects and privileges, 3F a missing schema. A
	// server that is stopping or full also answers with an error code.
	if errors.As(err, &rejected) && (strings.HasPrefix(rejected.Code, "42") || strings.HasPrefix(rejected.Code, "3F")) || err == nil && !ok {
		return false, errIncompatible
	}
	if err != nil {
		return false, errors.New("wallet database is unavailable")
	}
	return true, nil
}

// demoPasswords starts every password published in compose.yaml.
const demoPasswords = "local-demo-"

func localPool(ctx context.Context) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig("")
	if err != nil || os.Getenv("PGDATABASE") == "" || cfg.ConnConfig.User != "wallet_app" {
		return nil, errors.New("expected a local database and wallet_app login")
	}
	// "db" is the Compose service on a private network.
	if cfg.ConnConfig.Host != "127.0.0.1" && cfg.ConnConfig.Host != "localhost" && cfg.ConnConfig.Host != "db" {
		return nil, errors.New("expected a local PostgreSQL host")
	}
	for _, fallback := range cfg.ConnConfig.Fallbacks {
		if fallback.Host != cfg.ConnConfig.Host {
			return nil, errors.New("unexpected PostgreSQL fallback host")
		}
	}
	return openPool(ctx, cfg)
}

// livePool accepts only a verified server: the certificate must chain to a
// trusted authority and name the configured host, on every fallback too.
func livePool(ctx context.Context) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig("")
	if err != nil {
		return nil, errors.New("invalid wallet database configuration")
	}
	if os.Getenv("PGHOST") == "" || os.Getenv("PGDATABASE") == "" || cfg.ConnConfig.User != "wallet_app" {
		return nil, errors.New("live mode needs a database host, name and wallet_app login")
	}
	if cfg.ConnConfig.Password == "" || strings.HasPrefix(cfg.ConnConfig.Password, demoPasswords) {
		return nil, errors.New("live mode needs its own database password")
	}
	verified := verifies(cfg.ConnConfig.TLSConfig, cfg.ConnConfig.Host)
	for _, fallback := range cfg.ConnConfig.Fallbacks {
		verified = verified && verifies(fallback.TLSConfig, fallback.Host)
	}
	if !verified {
		return nil, errors.New("live mode needs PGSSLMODE=verify-full")
	}
	return openPool(ctx, cfg)
}

func verifies(c *tls.Config, host string) bool {
	return c != nil && !c.InsecureSkipVerify && c.ServerName == host
}

func openPool(ctx context.Context, cfg *pgxpool.Config) (*pgxpool.Pool, error) {
	cfg.PrepareConn = checkRuntime
	return newPool(ctx, cfg)
}

func newPool(ctx context.Context, cfg *pgxpool.Config) (*pgxpool.Pool, error) {
	cfg.ConnConfig.ConnectTimeout = 3 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("invalid wallet database configuration")
	}
	return pool, nil
}

func readiness(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		// Acquire runs the same schema and privilege checks as application traffic.
		conn, err := pool.Acquire(ctx)
		if err != nil {
			outcome := "database_unavailable"
			if errors.Is(err, errIncompatible) {
				outcome = "schema_incompatible"
			}
			edge.Reject(w, r, http.StatusServiceUnavailable, "unavailable", outcome)
			return
		}
		conn.Release()
		edge.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}
