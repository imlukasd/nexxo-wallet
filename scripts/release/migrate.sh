#!/bin/sh
# nexxo-fp: 16ab5e9e
# Apply pending migrations once as the migration login, then exit.
# 003 creates its table without SET ROLE, so the connection must assume the owner.
# Give up on a busy table instead of queueing every wallet request behind the DDL.
set -eu
export GOOSE_DRIVER=postgres GOOSE_DBSTRING="role=wallet_owner lock_timeout=5s"
goose -dir db -table migration.goose_db_version up
psql -Xq -v ON_ERROR_STOP=1 <<'SQL'
SET ROLE wallet_owner;
GRANT USAGE ON SCHEMA migration TO wallet_app;
GRANT SELECT ON migration.goose_db_version TO wallet_app;
SQL
echo "migrations complete"
