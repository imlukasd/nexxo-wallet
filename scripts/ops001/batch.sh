#!/bin/sh
# nexxo-fp: b8a2df88
# BATCH-02: the operator's side of a batch. The hold covers it, the ledger check
# finds a batch that disagrees with its payments, and backups keep it.
. scripts/ops001/lib.sh
# job <script> [args] prints the exit code. The output goes to $tmp/job.log.
job() {
    code=0
    dc run --rm -T --no-deps migrate "$@" >"$tmp/job.log" 2>&1 </dev/null || code=$?
    echo "$code"
}
admin() { dc run --rm -T bootstrap "$@"; }
count() { tr ' ' '\n' <"$tmp/job.log" | sed -n "s/^$1=//p"; }
stops() { sql "SELECT count(*) FROM app.write_stops WHERE cleared_at IS NULL"; }
batch() {
    post alice /v1/batches "{\"lines\":[{\"to\":\"binh\",\"amount\":\"$2\"},{\"to\":\"chi\",\"amount\":\"$3\"}],\"pin\":\"482915\"}" \
        -H "X-Actor-ID: $(cat "$tmp/alice.id")" -H "Idempotency-Key: $1"
}
digest() {
    sql "SELECT md5(string_agg(b::text, '|' ORDER BY b.id)) FROM app.batches b"
    sql "SELECT md5(string_agg(l::text, '|' ORDER BY l.batch_id, l.line)) FROM app.batch_lines l"
    sql "SELECT md5(string_agg(d::text, '|' ORDER BY d.seq)) FROM app.decisions d"
}
start
for name in alice binh chi; do join "$name"; done
paid=$(uuid4)
denied=$(uuid4)
same "batch" 201 "$(batch "$paid" 250000 120000)"
same "denied batch" 422 "$(batch "$denied" 500000 400000)"
same "alice" 630000 "$(balance alice)"
same "binh" 1250000 "$(balance binh)"
same "chi" 1120000 "$(balance chi)"
same "clean ledger" 0 "$(job reconcile.sh)"
same "batch faults" 0 "$(count batch)"
pass "a batch and a refused batch leave a clean ledger"

WALLET_WRITES=stopped dc up -d app >/dev/null 2>&1 || fail "start with writes stopped"
await /readyz 200
same "batch during a hold" 503 "$(batch "$(uuid4)" 10000 10000)"
same "alice during a hold" 630000 "$(balance alice)"
dc up -d app >/dev/null 2>&1 || fail "start with writes open"
await /readyz 200
pass "the hold stops batches too"

# Each fault leaves every balance equal to the ledger, so only a check of the
# batch itself can see it.
line="SELECT batch_id, line FROM app.batch_lines WHERE target = 'chi' AND decision_id IS NOT NULL"
sql "CREATE TABLE migration.lines AS SELECT * FROM app.batch_lines;
    CREATE TABLE migration.heads AS SELECT * FROM app.batches" >/dev/null
fault() {
    sql "SET session_replication_role = replica; $2" >/dev/null
    same "$1: exit" 1 "$(job reconcile.sh)"
    same "$1: batches" 1 "$(count batch)"
    same "$1: balances" 0 "$(count balance)"
    same "$1: stops" 1 "$(stops)"
    sql "SET session_replication_role = replica; DELETE FROM app.batch_lines; DELETE FROM app.batches;
        INSERT INTO app.batches SELECT * FROM migration.heads;
        INSERT INTO app.batch_lines SELECT * FROM migration.lines" >/dev/null
    same "$1: resume" 0 "$(job resume.sh)"
    pass "the ledger check finds $1"
}
fault "a missing line" "DELETE FROM app.batch_lines WHERE (batch_id, line) IN ($line)"
fault "a line without its payment" "UPDATE app.batch_lines SET decision_id = NULL WHERE (batch_id, line) IN ($line)"
fault "another amount" "UPDATE app.batch_lines SET amount = amount + 1 WHERE (batch_id, line) IN ($line)"
fault "two swapped amounts" "UPDATE app.batch_lines SET amount = 370000 - amount WHERE batch_id IN (SELECT batch_id FROM ($line) AS x)"
fault "another recipient" "UPDATE app.batch_lines SET target = 'alice' WHERE (batch_id, line) IN ($line)"
fault "a batch without its lines" "DELETE FROM app.batch_lines WHERE batch_id IN (SELECT batch_id FROM ($line) AS x)"
fault "another payer" "UPDATE app.batches SET debit = '$(cat "$tmp/binh.id")' WHERE outcome = 'posted'"
fault "a refusal that was paid" "UPDATE app.batch_lines SET decision_id = (SELECT id FROM app.decisions WHERE kind = 'seed' LIMIT 1)
    WHERE target = 'chi' AND decision_id IS NULL"
fault "a refusal without its reason" "UPDATE app.batches SET outcome = 'line_refused' WHERE outcome = 'insufficient_funds'"
sql "DROP TABLE migration.lines, migration.heads" >/dev/null
dc restart app >/dev/null 2>&1
await /readyz 200

digest >"$tmp/before"
admin backup.sh >"$tmp/wallet.dump" 2>"$tmp/job.log" || fail "backup: $(cat "$tmp/job.log")"
empty() {
    dc down -v --timeout 20 >/dev/null 2>&1
    dc up -d --wait db >/dev/null 2>&1 || fail "empty database"
    admin bootstrap.sh >/dev/null 2>&1 || fail "bootstrap"
}
empty
admin restore.sh <"$tmp/wallet.dump" >"$tmp/job.log" 2>&1 || fail "restore: $(tail -20 "$tmp/job.log")"
digest >"$tmp/after"
cmp -s "$tmp/before" "$tmp/after" || fail "restored batches differ from the backup"
start
same "sign in" 200 "$(post alice /v1/login '{"handle":"alice","password":"synthetic demo passphrase"}')"
same "repeat a paid key" 201 "$(batch "$paid" 250000 120000)"
same "repeat a denied key" 422 "$(batch "$denied" 500000 400000)"
same "alice after the restore" 630000 "$(balance alice)"
same "ledger after the restore" 0 "$(job reconcile.sh)"
pass "a backup keeps batches and their keys"

# A backup from before batches existed restores first and migrates after.
empty
dc run --rm -T --entrypoint sh migrate -c 'GOOSE_DRIVER=postgres GOOSE_DBSTRING=role=wallet_owner \
    goose -dir db -table migration.goose_db_version up-to 11' >/dev/null 2>&1 || fail "old schema"
sql "INSERT INTO app.users (handle, password_phc) VALUES ('minh', 'synthetic'), ('shop', 'synthetic')" >/dev/null
sql "SELECT app.send(id, gen_random_uuid(), 'shop', 250000) FROM app.users WHERE handle = 'minh'" >/dev/null
admin backup.sh >"$tmp/old.dump" 2>/dev/null || fail "old backup"
empty
admin restore.sh <"$tmp/old.dump" >"$tmp/job.log" 2>&1 || fail "restore of an old backup: $(tail -20 "$tmp/job.log")"
same "migration after an old backup" 0 "$(job migrate.sh)"
same "ledger after an old backup" 0 "$(job reconcile.sh)"
same "batch check after an old backup" 0 "$(count batch)"
pass "a backup from before batches restores and migrates"
