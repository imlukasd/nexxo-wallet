#!/bin/sh
# nexxo-fp: 061d2269
# REC-01..03 and STOP-03: the check compares every wallet with the journal, a
# mismatch stops writes in the database, and only a clean ledger reopens them.
. scripts/ops001/lib.sh
# job <script> [docker args] prints the exit code. The output goes to $tmp/job.log.
job() {
    script=$1 code=0
    shift
    dc run --rm -T --no-deps "$@" migrate "$script" >"$tmp/job.log" 2>&1 </dev/null || code=$?
    echo "$code"
}
count() { tr ' ' '\n' <"$tmp/job.log" | sed -n "s/^$1=//p"; }
stops() { sql "SELECT count(*) FROM app.write_stops WHERE cleared_at IS NULL"; }
start
for name in alice binh chi; do join "$name"; done
alice=$(cat "$tmp/alice.id") binh=$(cat "$tmp/binh.id") chi=$(cat "$tmp/chi.id")
cash=00000000-0000-0000-0000-000000000000
same "send" 201 "$(send alice binh 120000 "$(uuid4)")"
same "denied send" 422 "$(send alice binh 900000 "$(uuid4)")"

same "clean ledger" 0 "$(job reconcile.sh)"
# Transfers commit in both directions while the check reads. Mixing two
# snapshots would report a difference that never existed.
i=0
while [ "$i" -lt 1500 ]; do
    echo "SELECT app.send('$alice', gen_random_uuid(), 'binh', 7, 1);"
    echo "SELECT app.send('$binh', gen_random_uuid(), 'alice', 7, 1);"
    i=$((i + 1))
done >"$tmp/load.sql"
dc exec -T db psql -Xq -U postgres -d wallet -v ON_ERROR_STOP=1 -o /dev/null <"$tmp/load.sql" >"$tmp/load.log" 2>&1 &
load=$!
runs=0
while kill -0 "$load" 2>/dev/null; do
    same "check during transfers" 0 "$(job reconcile.sh)"
    runs=$((runs + 1))
done
wait "$load" || fail "background transfers"
[ "$runs" -gt 0 ] || fail "no check overlapped the transfers"
same "transfers under load" 3001 "$(sql "SELECT count(*) FROM app.decisions WHERE kind = 'send' AND outcome = 'posted'")"
same "stops on a clean ledger" 0 "$(stops)"
pass "REC-03 a clean ledger passes, also during $runs overlapping checks"

# damaged <name> <kind> <count> <break SQL> <repair SQL>
damaged() {
    sql "$4" >/dev/null
    same "$1: exit" 1 "$(job reconcile.sh)"
    same "$1: $2" "$3" "$(count "$2")"
    if grep -Eq "alice|binh|chi|$alice|$binh|$chi" "$tmp/job.log"; then fail "$1: the report names a user"; fi
    same "$1: repeated" 1 "$(job reconcile.sh)"
    same "$1: open stops" 1 "$(stops)"
    before=$(ledger)
    same "$1: transfer" 503 "$(send binh chi 10000 "$(uuid4)")"
    same "$1: signup" 503 "$(signup dora)"
    same "$1: ledger" "$before" "$(ledger)"
    same "$1: users" 3 "$(sql "SELECT count(*) FROM app.users")"
    same "$1: readiness" 503 "$(status /readyz)"
    same "$1: sign in" 200 "$(post binh /v1/login '{"handle":"binh","password":"synthetic demo passphrase"}')"
    same "$1: early resume" 1 "$(job resume.sh)"
    same "$1: still stopped" 1 "$(stops)"
    sql "$5" >/dev/null
    same "$1: transfer before resume" 503 "$(send binh chi 10000 "$(uuid4)")"
    same "$1: resume" 0 "$(job resume.sh)"
    dc restart app >/dev/null 2>&1
    await /readyz 200
    same "$1: transfer after resume" 201 "$(send binh chi 10000 "$(uuid4)")"
}
damaged "offsetting balances" balance 2 \
    "UPDATE app.accounts SET balance = balance + CASE id WHEN '$alice' THEN 10000 ELSE -10000 END WHERE id IN ('$alice', '$binh')" \
    "UPDATE app.accounts SET balance = balance - CASE id WHEN '$alice' THEN 10000 ELSE -10000 END WHERE id IN ('$alice', '$binh')"
pass "REC-01 balances that are wrong but still add up"
# Entry and balances agree with each other. Only the named recipient does not.
damaged "wrong recipient" recipient 1 \
    "UPDATE app.decisions SET credit = '$chi' WHERE debit = '$alice' AND amount = 120000 AND outcome = 'posted';
     UPDATE app.accounts SET balance = balance + CASE id WHEN '$chi' THEN 120000 ELSE -120000 END WHERE id IN ('$chi', '$binh')" \
    "UPDATE app.decisions SET credit = '$binh' WHERE debit = '$alice' AND amount = 120000 AND outcome = 'posted';
     UPDATE app.accounts SET balance = balance - CASE id WHEN '$chi' THEN 120000 ELSE -120000 END WHERE id IN ('$chi', '$binh')"
# The final balances are right, so only the running one shows the overdraft.
damaged "temporary overdraft" overdraft 1 \
    "ALTER TABLE app.decisions DISABLE TRIGGER apply_posting;
     INSERT INTO app.decisions (kind, debit, credit, k, target, amount, outcome) VALUES
         ('send', '$alice', '$binh', gen_random_uuid(), 'binh', 900001, 'posted'),
         ('send', '$binh', '$alice', gen_random_uuid(), 'alice', 900001, 'posted');
     ALTER TABLE app.decisions ENABLE TRIGGER apply_posting" \
    "DELETE FROM app.decisions WHERE amount = 900001"
pass "REC-02 a payment to the wrong wallet and a repaid overdraft"
damaged "missing opening entry" opening 1 \
    "DELETE FROM app.decisions WHERE kind = 'seed' AND credit = '$chi'" \
    "ALTER TABLE app.decisions DISABLE TRIGGER apply_posting;
     UPDATE app.accounts SET balance = (SELECT sum(CASE WHEN credit = '$chi' THEN amount ELSE -amount END)
         FROM app.decisions WHERE outcome = 'posted' AND '$chi' IN (debit, credit)) + 1000000 WHERE id = '$chi';
     INSERT INTO app.decisions (kind, debit, credit, amount, outcome) VALUES ('seed', '$cash', '$chi', 1000000, 'posted');
     ALTER TABLE app.decisions ENABLE TRIGGER apply_posting"
pass "STOP-03 writes reopen only after a repair and a clean check"

# Not being able to look is neither clean nor damaged.
same "unreachable check" 2 "$(job reconcile.sh -e PGPASSWORD=wrong)"
same "resume without a check" 2 "$(job resume.sh -e PGPASSWORD=wrong)"
same "stops after an unreachable check" 0 "$(stops)"
same "send after an unreachable check" 201 "$(send binh chi 10000 "$(uuid4)")"
pass "a check that cannot run has its own exit code and stops nothing"
