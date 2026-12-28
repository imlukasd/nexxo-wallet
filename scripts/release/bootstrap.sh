#!/bin/sh
# nexxo-fp: 4a5f175c
# Create the database roles and the migration schema. Needs a superuser,
# so it runs apart from migrations. Safe to repeat: it also rotates passwords.
set -eu
: "${WALLET_APP_PASSWORD:?}" "${WALLET_MIGRATOR_PASSWORD:?}"
psql -Xq -v ON_ERROR_STOP=1 <<'SQL'
-- ALTER ROLE carries a password in its text. Keep it out of the server log.
SET log_statement = 'none';
SET log_min_duration_statement = -1;
SET log_min_error_statement = 'panic';
\getenv app_password WALLET_APP_PASSWORD
\getenv migrator_password WALLET_MIGRATOR_PASSWORD
-- Optional. Without it the assistant cannot sign in and /mcp stays off.
\set agent_password ''
\getenv agent_password WALLET_AGENT_PASSWORD
SELECT 'CREATE ROLE wallet_owner NOLOGIN'
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'wallet_owner') \gexec
SELECT 'CREATE ROLE wallet_migrator LOGIN NOINHERIT'
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'wallet_migrator') \gexec
SELECT 'CREATE ROLE wallet_app LOGIN'
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'wallet_app') \gexec
SELECT 'CREATE ROLE wallet_agent LOGIN'
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'wallet_agent') \gexec
ALTER ROLE wallet_migrator PASSWORD :'migrator_password';
ALTER ROLE wallet_app PASSWORD :'app_password';
SELECT format('ALTER ROLE wallet_agent PASSWORD %L', NULLIF(:'agent_password', '')) \gexec
-- Two images overlap in a deployment, each with up to 4 connections.
ALTER ROLE wallet_agent CONNECTION LIMIT 8;
ALTER ROLE wallet_agent SET statement_timeout = '3s';
GRANT wallet_owner TO wallet_migrator WITH INHERIT FALSE, SET TRUE;
SELECT format('GRANT CREATE ON DATABASE %I TO wallet_owner', current_database()) \gexec
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA IF NOT EXISTS migration AUTHORIZATION wallet_owner;
SQL
echo "bootstrap complete"
