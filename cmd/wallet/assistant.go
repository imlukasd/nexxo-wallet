// nexxo-fp: f00348bb
package main

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"nexxo.local/wallet/internal/agent"
)

// The login of the assistant must be able to run its seven functions and nothing
// else. This looks at everything in our schemas, so a right that a later
// migration grants by mistake closes /mcp as well.
const assistantSQL = `
SELECT current_user = 'wallet_agent' AND session_user = current_user
   AND NOT (SELECT rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls FROM pg_catalog.pg_roles WHERE rolname = current_user)
   AND NOT EXISTS (SELECT FROM pg_catalog.pg_auth_members WHERE member = current_user::regrole)
   AND NOT has_database_privilege(current_database(), 'CREATE')
   AND NOT EXISTS (
       SELECT FROM pg_catalog.pg_namespace
       WHERE nspname IN ('app', 'migration', 'public') AND has_schema_privilege(oid, 'CREATE')
   )
   AND NOT EXISTS (
       SELECT FROM pg_catalog.pg_class AS c JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
       WHERE n.nspname IN ('app', 'migration', 'public') AND CASE
           WHEN c.relkind = 'S' THEN has_sequence_privilege(c.oid, 'USAGE,SELECT,UPDATE')
           WHEN c.relkind IN ('r', 'v', 'm', 'p') THEN has_any_column_privilege(c.oid, 'SELECT,INSERT,UPDATE,REFERENCES')
               OR has_table_privilege(c.oid, 'DELETE,TRUNCATE,TRIGGER')
           ELSE false END
   )
   AND (SELECT array_agg(p.oid::regprocedure::text ORDER BY p.oid::regprocedure::text) FROM pg_catalog.pg_proc AS p
       WHERE p.pronamespace IN (SELECT oid FROM pg_catalog.pg_namespace WHERE nspname IN ('app', 'migration', 'public')) AND has_function_privilege(p.oid, 'EXECUTE')) = ARRAY[
       'app.agent_balance(bytea)', 'app.agent_identity(bytea)', 'app.agent_intent(bytea,uuid)', 'app.agent_prepare(bytea,text[],bigint[])',
       'app.agent_recipients(bytea,text)',
       'app.agent_summary(bytea,timestamp with time zone,timestamp with time zone,text,text)',
       'app.agent_transactions(bytea,text,text,timestamp with time zone,timestamp with time zone,uuid,integer)']`

// assistantPool is nil unless the login has a password. It connects like the
// wallet, to the same verified server, but in a small pool of its own, so many
// questions cannot take connections from transfers.
func assistantPool(ctx context.Context, live bool, cfg *pgxpool.Config) (*pgxpool.Pool, error) {
	password := os.Getenv("WALLET_AGENT_PASSWORD")
	if password == "" {
		return nil, nil
	}
	if live && strings.HasPrefix(password, demoPasswords) {
		return nil, errors.New("live mode needs its own database password")
	}
	cfg.ConnConfig.User, cfg.ConnConfig.Password = "wallet_agent", password
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "3s"
	cfg.MinConns, cfg.MaxConns = 0, 4
	cfg.PrepareConn = checkAssistant
	return newPool(ctx, cfg)
}

func checkAssistant(ctx context.Context, conn *pgx.Conn) (bool, error) {
	var ok bool
	err := conn.QueryRow(ctx, assistantSQL).Scan(&ok)
	var rejected *pgconn.PgError
	if errors.As(err, &rejected) && (strings.HasPrefix(rejected.Code, "42") || strings.HasPrefix(rejected.Code, "3F")) || err == nil && !ok {
		return false, agent.ErrUnsafe
	}
	return err == nil, err
}
