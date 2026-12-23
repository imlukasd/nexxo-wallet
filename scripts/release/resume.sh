#!/bin/sh
# nexxo-fp: dff32a41
# Reopen writes after a repair, only if the ledger is clean. Restart the app
# afterwards: a process that found a fault itself also remembers it.
# Exit 0: open. 1: still damaged. 2: could not check, or a new report arrived.
set -eu
# A check that hangs would never alert anyone.
export PGCONNECT_TIMEOUT=10 PGOPTIONS="-c lock_timeout=5s -c statement_timeout=5min"
dir=$(dirname "$0")
result=$({
    # A report during the check changes the row this snapshot saw, and the
    # update then fails instead of clearing a fault nobody looked at.
    echo 'SET ROLE wallet_owner; BEGIN ISOLATION LEVEL REPEATABLE READ;'
    cat "$dir/reconcile.sql"
    cat <<'SQL'
\if :clean
    UPDATE app.write_stops SET cleared_at = clock_timestamp() WHERE cleared_at IS NULL;
    COMMIT;
\else
    ROLLBACK;
\endif
-- A report that arrived after the snapshot leaves a stop open.
SELECT EXISTS (SELECT FROM app.write_stops WHERE cleared_at IS NULL) AS stopped \gset
\echo :clean:stopped :report
SQL
} | psql -XqAt -v ON_ERROR_STOP=1) || { echo "writes stay stopped: the check did not finish" >&2; exit 2; }
echo "${result#?? }"
case "$result" in
"tf "*) echo "writes open" >&2 ;;
"tt "*) echo "writes stay stopped: a new report arrived, run this again" >&2; exit 2 ;;
"f"?" "*) echo "writes stay stopped" >&2; exit 1 ;;
*) echo "ledger check gave no result" >&2; exit 2 ;;
esac
