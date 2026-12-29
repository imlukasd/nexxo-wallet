#!/bin/sh
# nexxo-fp: 3945bf47
# RES-01..06: reopening writes. A stop survives everything except a clean check
# by the owner, and a job that could not do its work says so with its exit code.
. scripts/ops001/lib.sh
job() {
    script=$1 code=0
    shift
    dc run --rm -T --no-deps "$@" migrate "$script" >"$tmp/job.log" 2>&1 </dev/null || code=$?
    echo "$code"
}
stops() { sql "SELECT count(*) FROM app.write_stops WHERE cleared_at IS NULL"; }
stop() { sql "SELECT app.stop_writes('integrity')" >/dev/null; }
found() { grep -q "$1" "$tmp/job.log" || fail "the report lacks $1"; }
start
for name in alice binh; do join "$name"; done
alice=$(cat "$tmp/alice.id")
same "send" 201 "$(send alice binh 120000 "$(uuid4)")"

# The wallet has already spent, so the place of its opening entry matters.
recompute="UPDATE app.accounts AS a SET balance = (
    SELECT sum(CASE side WHEN 'credit' THEN amount ELSE -amount END)
    FROM app.postings WHERE account_id = a.id) WHERE a.owner_id IS NOT NULL"
lost="kind = 'seed' AND credit = '$alice'"
columns="id, seq, kind, debit, credit, amount, k, target, outcome, recorded_at"
sql "CREATE TABLE public.lost AS SELECT $columns FROM app.decisions WHERE $lost; DELETE FROM app.decisions WHERE $lost" >/dev/null
same "lost opening entry" 1 "$(job reconcile.sh)"
found opening=1
sql "BEGIN; INSERT INTO app.decisions (kind, debit, credit, amount, outcome) SELECT kind, debit, credit, amount, outcome FROM public.lost; $recompute; COMMIT" >/dev/null
same "entry put back at the end" 1 "$(job resume.sh)"
found overdraft=1
sql "BEGIN; DELETE FROM app.decisions WHERE $lost;
    INSERT INTO app.decisions ($columns) OVERRIDING SYSTEM VALUE SELECT $columns FROM public.lost; $recompute; COMMIT" >/dev/null
same "entry put back in its place" 0 "$(job resume.sh)"
same "stops after the repair" 0 "$(stops)"
same "balance after the repair" 880000 "$(balance alice)"
pass "RES-01 a wallet that has spent can be repaired and reopened"

# This session reports a fault while resume.sh is between its snapshot and the
# clearing. The locked table makes that order certain.
report_during() {
    dc exec -T db psql -Xq -U postgres -d wallet -v ON_ERROR_STOP=1 -o /dev/null >"$tmp/report.log" 2>&1 <<'SQL' &
BEGIN;
LOCK TABLE app.users IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
    FOR i IN 1..200 LOOP
        IF EXISTS (SELECT FROM pg_locks WHERE NOT granted AND relation = 'app.users'::regclass) THEN RETURN; END IF;
        PERFORM pg_sleep(0.05);
    END LOOP;
    RAISE EXCEPTION 'resume.sh never waited';
END $$;
SELECT app.stop_writes('integrity');
COMMIT;
SQL
    reporter=$!
    until [ "$(sql "SELECT count(*) FROM pg_locks WHERE granted AND mode = 'AccessExclusiveLock' AND relation = 'app.users'::regclass")" = 1 ]; do
        kill -0 "$reporter" 2>/dev/null || fail "$1: reporter: $(cat "$tmp/report.log")"
    done
    same "$1: exit" 2 "$(job resume.sh)"
    wait "$reporter" || fail "$1: reporter: $(cat "$tmp/report.log")"
    same "$1: stops" 1 "$(stops)"
    if grep -q 'writes open' "$tmp/job.log"; then fail "$1: claims that writes are open"; fi
}
report_during "first report"
report_during "repeated report"
pass "RES-02 a fault reported while reopening keeps writes stopped"

# Without its check, resume.sh must not fall through to clearing the stop.
dc run --rm -T --no-deps --entrypoint sh migrate -c 'mkdir /tmp/alone && cp /migrate/resume.sh /tmp/alone && sh /tmp/alone/resume.sh' >"$tmp/job.log" 2>&1 </dev/null && code=0 || code=$?
same "missing check" 2 "$code"
same "stops without a check" 1 "$(stops)"
pass "RES-03 no check, no reopening"

sql "UPDATE app.write_stops SET cleared_at = now()" >/dev/null
sql "UPDATE app.accounts SET balance = balance + 1 WHERE id = '$alice';
    ALTER FUNCTION app.stop_writes(text) RENAME TO broken" >/dev/null
same "damage without a stop" 3 "$(job reconcile.sh)"
found 'NOT STOPPED'
sql "UPDATE app.accounts SET balance = balance - 1 WHERE id = '$alice';
    ALTER FUNCTION app.broken(text) RENAME TO stop_writes" >/dev/null
dc exec -T db psql -Xq -U postgres -d wallet -o /dev/null \
    -c "BEGIN; LOCK TABLE app.users IN ACCESS EXCLUSIVE MODE; SELECT pg_sleep(12)" >/dev/null 2>&1 &
until [ "$(sql "SELECT count(*) FROM pg_locks WHERE granted AND mode = 'AccessExclusiveLock' AND relation = 'app.users'::regclass")" = 1 ]; do :; done
same "blocked check" 2 "$(job reconcile.sh)"
wait $!
same "stops after a blocked check" 0 "$(stops)"
pass "RES-04 damage that could not be stopped and a blocked check have their own exit codes"

sql "ALTER TABLE app.users DISABLE TRIGGER provision_wallet;
    INSERT INTO app.users (handle, password_phc) VALUES ('nowallet', 'synthetic');
    ALTER TABLE app.users ENABLE TRIGGER provision_wallet" >/dev/null
same "user without a wallet" 1 "$(job reconcile.sh)"
found ownership=1
sql "DELETE FROM app.users WHERE handle = 'nowallet'" >/dev/null
# An old snapshot would hide the stop from the signup trigger.
if sql "BEGIN ISOLATION LEVEL REPEATABLE READ; INSERT INTO app.users (handle, password_phc) VALUES ('late', 'synthetic'); COMMIT" >/dev/null 2>"$tmp/late.log"; then
    fail "signup accepted an old snapshot"
fi
grep -q 'READ COMMITTED' "$tmp/late.log" || fail "signup was refused for another reason"
pass "RES-05 a user without a wallet is found, and signup needs a fresh snapshot"

WALLET_WRITES=stopped dc up -d --no-deps app >/dev/null 2>&1
await /readyz 200
same "send during a hold" 503 "$(send alice binh 10000 "$(uuid4)")"
WALLET_WRITES='' dc up -d --no-deps app >/dev/null 2>&1
await /healthz 200
await /readyz 503
same "send after the hold" 503 "$(send alice binh 10000 "$(uuid4)")"
dc run --rm -T bootstrap backup.sh >"$tmp/stopped.dump" 2>/dev/null </dev/null || fail "backup during a stop"
dc down -v --timeout 20 >/dev/null 2>&1
dc up -d --wait db >/dev/null 2>&1 || fail "empty database"
dc run --rm -T bootstrap >/dev/null 2>&1 </dev/null || fail "bootstrap"
dc run --rm -T bootstrap restore.sh <"$tmp/stopped.dump" >"$tmp/job.log" 2>&1 || fail "restore: $(cat "$tmp/job.log")"
same "restored stop" 1 "$(stops)"
pass "RES-06 neither removing a hold nor a restore clears a stop"
