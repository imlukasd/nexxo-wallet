#!/bin/sh
# nexxo-fp: f6c1bda6
# OPS-A3: liveness, readiness and writes under unsafe schema, privileges and outage.
. scripts/ops001/lib.sh
start
app=$(dc ps -q app)
n=0
# unsafe <name> <break SQL> <repair SQL>. Signup is the write probe.
unsafe() {
    sql "$2" >/dev/null
    before=$(sql "SELECT count(*) FROM app.users")
    ready=$(status /readyz)
    n=$((n + 1))
    write=$(signup "probe$n")
    after=$(sql "SELECT count(*) FROM app.users")
    sql "$3" >/dev/null
    same "$1: liveness" 200 "$(status /healthz)"
    same "$1: readiness" 503 "$ready"
    same "$1: signup" 503 "$write"
    same "$1: users" "$before" "$after"
    same "$1: repaired" 200 "$(status /readyz)"
    pass "$1 stops traffic and writes"
}
unsafe "migration 4 missing" \
    "CREATE TABLE migration.saved AS SELECT * FROM migration.goose_db_version WHERE version_id >= 4;
     DELETE FROM migration.goose_db_version WHERE version_id >= 4" \
    "INSERT INTO migration.goose_db_version OVERRIDING SYSTEM VALUE SELECT * FROM migration.saved;
     DROP TABLE migration.saved"
unsafe "provisioning trigger disabled" \
    "ALTER TABLE app.users DISABLE TRIGGER provision_wallet" \
    "ALTER TABLE app.users ENABLE TRIGGER provision_wallet"
unsafe "balance trigger disabled" \
    "ALTER TABLE app.decisions DISABLE TRIGGER apply_posting" \
    "ALTER TABLE app.decisions ENABLE TRIGGER apply_posting"
unsafe "migration 6 missing" \
    "CREATE TABLE migration.saved AS SELECT * FROM migration.goose_db_version WHERE version_id >= 6;
     DELETE FROM migration.goose_db_version WHERE version_id >= 6" \
    "INSERT INTO migration.goose_db_version OVERRIDING SYSTEM VALUE SELECT * FROM migration.saved;
     DROP TABLE migration.saved"
unsafe "migration 8 missing" \
    "CREATE TABLE migration.saved AS SELECT * FROM migration.goose_db_version WHERE version_id >= 8;
     DELETE FROM migration.goose_db_version WHERE version_id >= 8" \
    "INSERT INTO migration.goose_db_version OVERRIDING SYSTEM VALUE SELECT * FROM migration.saved;
     DROP TABLE migration.saved"
unsafe "migration 10 missing" \
    "CREATE TABLE migration.saved AS SELECT * FROM migration.goose_db_version WHERE version_id >= 10;
     DELETE FROM migration.goose_db_version WHERE version_id >= 10" \
    "INSERT INTO migration.goose_db_version OVERRIDING SYSTEM VALUE SELECT * FROM migration.saved;
     DROP TABLE migration.saved"
unsafe "migration 11 missing" \
    "CREATE TABLE migration.saved AS SELECT * FROM migration.goose_db_version WHERE version_id >= 11;
     DELETE FROM migration.goose_db_version WHERE version_id >= 11" \
    "INSERT INTO migration.goose_db_version OVERRIDING SYSTEM VALUE SELECT * FROM migration.saved;
     DROP TABLE migration.saved"
unsafe "migration 12 missing" \
    "CREATE TABLE migration.saved AS SELECT * FROM migration.goose_db_version WHERE version_id >= 12;
     DELETE FROM migration.goose_db_version WHERE version_id >= 12" \
    "INSERT INTO migration.goose_db_version OVERRIDING SYSTEM VALUE SELECT * FROM migration.saved;
     DROP TABLE migration.saved"
unsafe "migration 13 missing" \
    "CREATE TABLE migration.saved AS SELECT * FROM migration.goose_db_version WHERE version_id >= 13;
     DELETE FROM migration.goose_db_version WHERE version_id >= 13" \
    "INSERT INTO migration.goose_db_version OVERRIDING SYSTEM VALUE SELECT * FROM migration.saved;
     DROP TABLE migration.saved"
unsafe "runtime inherits the owner" \
    "GRANT wallet_owner TO wallet_app" \
    "REVOKE wallet_owner FROM wallet_app"

# Every probe above used one of the ten signups a minute. A restart clears the count.
dc restart app >/dev/null 2>&1
await /readyz 200
unsafe "claim guard on decisions disabled" \
    "ALTER TABLE app.decisions DISABLE TRIGGER require_claim" \
    "ALTER TABLE app.decisions ENABLE TRIGGER require_claim"
unsafe "claim guard on batches disabled" \
    "ALTER TABLE app.batches DISABLE TRIGGER require_claim" \
    "ALTER TABLE app.batches ENABLE TRIGGER require_claim"
unsafe "migration 14 missing" \
    "CREATE TABLE migration.saved AS SELECT * FROM migration.goose_db_version WHERE version_id >= 14;
     DELETE FROM migration.goose_db_version WHERE version_id >= 14" \
    "INSERT INTO migration.goose_db_version OVERRIDING SYSTEM VALUE SELECT * FROM migration.saved;
     DROP TABLE migration.saved"
unsafe "migration 15 missing" \
    "CREATE TABLE migration.saved AS SELECT * FROM migration.goose_db_version WHERE version_id >= 15;
     DELETE FROM migration.goose_db_version WHERE version_id >= 15" \
    "INSERT INTO migration.goose_db_version OVERRIDING SYSTEM VALUE SELECT * FROM migration.saved;
     DROP TABLE migration.saved"
unsafe "migration 16 missing" \
    "CREATE TABLE migration.saved AS SELECT * FROM migration.goose_db_version WHERE version_id >= 16;
     DELETE FROM migration.goose_db_version WHERE version_id >= 16" \
    "INSERT INTO migration.goose_db_version OVERRIDING SYSTEM VALUE SELECT * FROM migration.saved;
     DROP TABLE migration.saved"
unsafe "runtime can change a signed-in connection" \
    "GRANT UPDATE ON app.agent_grants TO wallet_app" \
    "REVOKE UPDATE ON app.agent_grants FROM wallet_app"
# A later compatible migration must not take down the previous image.
sql "INSERT INTO migration.goose_db_version (version_id, is_applied) VALUES (17, true)"
same "newer schema" 200 "$(status /readyz)"
join alice
same "ledger" "1|0" "$(ledger)"
pass "a newer schema keeps this image serving"

dc stop db >/dev/null 2>&1
same "outage: liveness" 200 "$(status /healthz)"
same "outage: readiness" 503 "$(status /readyz)"
sleep 6
same "outage: app state" "running 0" "$(docker inspect -f '{{.State.Status}} {{.RestartCount}}' "$app")"
dc start db >/dev/null 2>&1
await /readyz 200
same "recovered balance" 1000000 "$(balance alice)"
dc logs --no-color --no-log-prefix app >"$tmp/app.log"
for outcome in schema_incompatible database_unavailable; do
    grep '"route":"/readyz"' "$tmp/app.log" | grep "\"outcome\":\"$outcome\"" | grep -q '"request_id":"[0-9a-f]\{32\}"' ||
        fail "readiness log has no $outcome with a request ID"
done
pass "database outage does not restart the app, is logged and recovers"
