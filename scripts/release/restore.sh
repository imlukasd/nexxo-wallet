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
cat >>"$tmp/restore.sql" <<'SQL'

DO $$
BEGIN
    IF EXISTS (
        SELECT FROM app.users AS u
        FULL JOIN (SELECT id FROM app.accounts WHERE owner_id IS NOT NULL) AS a ON a.id = u.id
        LEFT JOIN app.decisions AS d ON d.kind = 'seed' AND d.credit = u.id
        WHERE u.id IS NULL OR a.id IS NULL OR d.id IS NULL
    ) OR EXISTS (
        SELECT FROM app.postings WHERE account_id <> '00000000-0000-0000-0000-000000000000'
        GROUP BY account_id
        HAVING sum(CASE side WHEN 'credit' THEN amount ELSE -amount END) < 0
    ) THEN
        RAISE EXCEPTION 'restored ledger is inconsistent';
    END IF;
    -- A backup from before migration 004 has no stored balances yet. Keep the
    -- IFs nested: one condition would fail on the missing view.
    IF to_regclass('app.wallets') IS NOT NULL THEN
        IF EXISTS (
            SELECT FROM app.wallets AS w
            LEFT JOIN (
                SELECT account_id, sum(CASE side WHEN 'credit' THEN amount ELSE -amount END) AS total
                FROM app.postings GROUP BY account_id
            ) AS p ON p.account_id = w.id
            WHERE w.balance IS DISTINCT FROM p.total
        ) THEN
            RAISE EXCEPTION 'restored balances differ from the ledger';
        END IF;
    END IF;
END $$;
SQL
psql -Xq -v ON_ERROR_STOP=1 --single-transaction -f "$tmp/restore.sql" >/dev/null
echo "restore complete"
