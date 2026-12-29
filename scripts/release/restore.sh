#!/bin/sh
# nexxo-fp: 50f5a98e
# Restore a backup from standard input into a bootstrapped, empty database.
# Everything runs in one transaction: the full ledger appears, or nothing.
set -eu
umask 077
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
used=$(psql -XqAt -v ON_ERROR_STOP=1 -c "SELECT to_regnamespace('app') IS NOT NULL")
[ "$used" = f ] || { echo "refusing to restore: this database already holds a wallet" >&2; exit 1; }
cat >"$tmp/dump"
# Convert first. A truncated archive must fail before any statement runs.
pg_restore --file="$tmp/ledger.sql" "$tmp/dump"
# The check above can be outdated by now. Nothing here drops wallet objects: if
# a migration ran meanwhile, dropping the used schema fails and all rolls back.
echo 'DROP SCHEMA migration RESTRICT;' >"$tmp/restore.sql"
cat "$tmp/ledger.sql" >>"$tmp/restore.sql"
# A token or sign-in that was ended after the backup must not come back. Older backups have none.
cat >>"$tmp/restore.sql" <<'SQL'
SELECT to_regclass('app.agent_tokens') IS NOT NULL AS agents \gset
\if :agents
    DELETE FROM app.agent_tokens;
\endif
SELECT to_regclass('app.agent_grants') IS NOT NULL AS signed_in \gset
\if :signed_in
    DELETE FROM app.agent_grants;
    DELETE FROM app.agent_codes;
\endif
SQL
cat "$(dirname "$0")/reconcile.sql" >>"$tmp/restore.sql"
cat >>"$tmp/restore.sql" <<'SQL'
\if :clean
\else
    SELECT set_config('wallet.report', :'report', true);
    DO $$ BEGIN RAISE EXCEPTION 'refusing to restore, restored %', current_setting('wallet.report'); END $$;
\endif
SQL
psql -Xq -v ON_ERROR_STOP=1 --single-transaction -f "$tmp/restore.sql" >/dev/null
echo "restore complete"
