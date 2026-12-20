// nexxo-fp: 526e1492
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nexxo.local/wallet/internal/edge"
)

// Check the effective login and required objects without reading user data.
// The runtime role deliberately cannot read the migration owner's tables.
const runtimeSQL = `
SELECT current_user = 'wallet_app' AND session_user = current_user
   AND NOT pg_has_role(current_user, 'wallet_owner', 'MEMBER')
   AND NOT has_schema_privilege('app', 'CREATE')
   AND NOT has_table_privilege('app.decisions', 'INSERT,UPDATE,DELETE,TRUNCATE')
   AND NOT has_table_privilege('app.accounts', 'INSERT,UPDATE,DELETE,TRUNCATE')
   AND has_table_privilege('app.users', 'SELECT')
   AND has_table_privilege('app.users', 'INSERT')
   AND has_table_privilege('app.sessions', 'SELECT')
   AND has_table_privilege('app.sessions', 'DELETE')
   AND has_column_privilege('app.sessions', 'token_digest', 'INSERT')
   AND has_column_privilege('app.sessions', 'user_id', 'INSERT')
   AND has_table_privilege('app.journal', 'SELECT')
   AND has_table_privilege('app.postings', 'SELECT')
   AND has_table_privilege('app.receipts', 'SELECT')
   AND has_function_privilege('app.send(uuid,uuid,text,bigint)', 'EXECUTE')
   AND EXISTS (
       SELECT FROM pg_catalog.pg_trigger
       WHERE tgrelid = 'app.users'::regclass AND tgname = 'provision_wallet'
         AND tgfoid = 'app.provision_wallet()'::regprocedure AND tgenabled IN ('O','A')
   )`

// Validate each checkout, including idle connections opened before a trigger
// or grant changed. A failing readiness probe alone cannot stop direct writes.
func checkRuntime(ctx context.Context, conn *pgx.Conn) (bool, error) {
	var ok bool
	if err := conn.QueryRow(ctx, runtimeSQL).Scan(&ok); err != nil || !ok {
		return false, errors.New("wallet database is unavailable or incompatible")
	}
	return true, nil
}

func localPool(ctx context.Context) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig("")
	if err != nil || os.Getenv("PGDATABASE") == "" || cfg.ConnConfig.User != "wallet_app" {
		return nil, errors.New("expected a local database and wallet_app login")
	}
	if cfg.ConnConfig.Host != "127.0.0.1" && cfg.ConnConfig.Host != "localhost" {
		return nil, errors.New("expected a loopback PostgreSQL host")
	}
	for _, fallback := range cfg.ConnConfig.Fallbacks {
		if fallback.Host != cfg.ConnConfig.Host {
			return nil, errors.New("unexpected PostgreSQL fallback host")
		}
	}
	cfg.ConnConfig.ConnectTimeout = 3 * time.Second
	cfg.PrepareConn = checkRuntime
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
			edge.Fail(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		conn.Release()
		edge.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}
