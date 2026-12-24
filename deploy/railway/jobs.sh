#!/bin/sh
# nexxo-fp: 57075ba8
# Create the roles, migrate and check the ledger once, then exit. Safe to repeat.
set -eu
: "${PGHOST:?}" "${PGDATABASE:?}" "${WALLET_DB_CA:?}" "${WALLET_SUPERUSER_PASSWORD:?}"
: "${WALLET_MIGRATOR_PASSWORD:?}" "${WALLET_APP_PASSWORD:?}"
printf '%s\n' "$WALLET_DB_CA" >/tmp/db-ca.crt
# Neither script below enforces a verified server, so set it for both.
export PGSSLMODE=verify-full PGSSLROOTCERT=/tmp/db-ca.crt
PGUSER=postgres PGPASSWORD=$WALLET_SUPERUSER_PASSWORD sh bootstrap.sh
export PGUSER=wallet_migrator PGPASSWORD="$WALLET_MIGRATOR_PASSWORD"
sh migrate.sh
sh reconcile.sh
