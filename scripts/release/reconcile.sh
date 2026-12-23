#!/bin/sh
# nexxo-fp: ddd4e073
# Check the whole ledger as the migration login. Reads take no wallet lock.
# Exit 0: clean. 1: damaged, and writes are now stopped. 2: could not check,
# which is neither. 3: damaged, but the stop could not be saved. Alert on all
# but 0.
set -eu
# A check that hangs would never alert anyone.
export PGCONNECT_TIMEOUT=10 PGOPTIONS="-c lock_timeout=5s -c statement_timeout=5min"
dir=$(dirname "$0")
result=$({ echo 'SET ROLE wallet_owner;'; cat "$dir/reconcile.sql"; echo '\echo :clean :report'; } |
    psql -XqAt -v ON_ERROR_STOP=1) || { echo "ledger check did not finish" >&2; exit 2; }
echo "${result#? }"
case "$result" in
"t "*) exit 0 ;;
"f "*) ;;
*) echo "ledger check gave no result" >&2; exit 2 ;;
esac
if psql -Xq -v ON_ERROR_STOP=1 -o /dev/null -c 'SET ROLE wallet_owner' -c "SELECT app.stop_writes('reconciliation')"; then
    echo "writes stopped" >&2
    exit 1
fi
echo "WRITES ARE NOT STOPPED: restart the app with WALLET_WRITES=stopped" >&2
exit 3
