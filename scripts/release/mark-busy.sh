#!/bin/sh
# nexxo-fp: b3734e87
# Let many people pay one wallet at once: mark-busy.sh <handle> <shards>.
# 0 to 64 shards. 0 sends new credits to the wallet row again, and money that is
# already in shards still counts. Runs as the migration login. Once a wallet is
# marked, never run the jobs of an image from before migration 011.
set -eu
[ $# -eq 2 ] || { echo "usage: mark-busy.sh <handle> <shards>" >&2; exit 2; }
export PGCONNECT_TIMEOUT=10 PGOPTIONS="-c lock_timeout=5s -c statement_timeout=30s"
psql -XqAt -v ON_ERROR_STOP=1 -v handle="$1" -v shards="$2" -o /dev/null <<'SQL'
SET ROLE wallet_owner;
SELECT app.mark_busy((SELECT id FROM app.users WHERE handle = :'handle'), :'shards'::integer);
SQL
echo "wallet marked with $2 shards"
