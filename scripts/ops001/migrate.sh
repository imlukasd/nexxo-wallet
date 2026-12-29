#!/bin/sh
# nexxo-fp: f1931724
# OPS-A2: one-shot migration, safe to repeat, and no app behind a failed migration.
. scripts/ops001/lib.sh
code() { docker inspect -f '{{.State.Status}} {{.State.ExitCode}}' "$(dc ps -aq "$1")"; }
versions() { sql "SELECT string_agg(version_id::text, ',' ORDER BY id) FROM migration.goose_db_version"; }

start
same "bootstrap" "exited 0" "$(code bootstrap)"
same "migrate" "exited 0" "$(code migrate)"
same "versions" 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16 "$(versions)"
same "object owner" wallet_owner \
    "$(sql "SELECT string_agg(DISTINCT pg_get_userbyid(relowner), ',') FROM pg_class WHERE relnamespace = 'app'::regnamespace")"
same "runtime access to versions" "true|false" \
    "$(sql "SELECT has_table_privilege('wallet_app','migration.goose_db_version','SELECT') || '|' ||
        has_table_privilege('wallet_app','migration.goose_db_version','INSERT,UPDATE,DELETE,TRUNCATE')")"
join alice
dc up -d --force-recreate >/dev/null 2>&1 || fail "second start"
await /readyz 200
same "migrate again" "exited 0" "$(code migrate)"
same "versions again" 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16 "$(versions)"
same "ledger" "1|0" "$(ledger)"
same "alice" 1000000 "$(balance alice)"
pass "bootstrap and migration are repeatable"

# The first statement would succeed alone. The file must roll back as a whole.
cat >"$tmp/src/db/017_broken.sql" <<'SQL'
-- +goose Up
SET LOCAL ROLE wallet_owner;
CREATE TABLE app.half_done (id int);
SELECT 1/0;
SQL
dc down --timeout 20 >/dev/null 2>&1
if up; then fail "compose up succeeded after a failed migration"; fi
case "$(code migrate)" in "exited 0"|running*) fail "broken migration did not fail" ;; esac
case "$(code app)" in running*) fail "app runs behind a failed migration" ;; esac
same "app port" 000 "$(status /healthz)"
same "versions after failure" 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16 "$(versions)"
same "partial objects" 0 "$(sql "SELECT count(*) FROM pg_class WHERE relname = 'half_done'")"
same "ledger after failure" "1|0" "$(ledger)"
pass "a failed migration stops the start and leaves schema and ledger unchanged"
