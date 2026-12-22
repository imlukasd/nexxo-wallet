#!/bin/sh
# nexxo-fp: db332498
# OPS-A4: stopping during a transfer gives one settled result.
. scripts/ops001/lib.sh
start
app=$(dc ps -q app)
grace=$(dc config --format json | tr -d ' \n' | sed -n 's/.*"stop_grace_period":"\([0-9]*\)s".*/\1/p')
# The server drains for up to 15 seconds. Compose kills after 10 by default.
[ "${grace:-10}" -gt 15 ] || fail "stop grace ${grace:-10}s does not exceed the 15s drain"
join alice
join binh

# hold <seconds>: lock alice's wallet from another session, then return once a send waits on it.
hold() {
    sql "BEGIN; SELECT FROM app.accounts WHERE id = '$(cat "$tmp/alice.id")' FOR UPDATE; SELECT pg_sleep($1); COMMIT" >/dev/null &
    holder=$!
    until_sql "SELECT count(*) FROM pg_stat_activity WHERE wait_event = 'PgSleep'" 1
    send alice binh 120000 "$key" >"$tmp/result" &
    sender=$!
    until_sql "SELECT count(*) FROM pg_stat_activity WHERE usename = 'wallet_app' AND cardinality(pg_blocking_pids(pid)) > 0" 1
}
until_sql() {
    i=0
    until [ "$(sql "$1")" = "$2" ]; do
        i=$((i + 1))
        [ "$i" -lt 30 ] || fail "transfer was never observed waiting"
        sleep 0.05
    done
}

key=$(uuid4)
hold 1.8
dc stop app >/dev/null 2>&1
wait "$sender" "$holder" || :
same "send during stop" 201 "$(cat "$tmp/result")"
id=$(field id "$tmp/alice.body")
same "app exit" "exited 0" "$(docker inspect -f '{{.State.Status}} {{.State.ExitCode}}' "$app")"
same "ledger after stop" "2|1" "$(ledger)"
dc start app >/dev/null 2>&1
await /readyz 200
same "replay after stop" 201 "$(send alice binh 120000 "$key")"
same "same receipt" "$id" "$(field id "$tmp/alice.body")"
same "ledger after replay" "2|1" "$(ledger)"
pass "SIGTERM lets the waiting transfer finish once"

key=$(uuid4)
hold 1.8
docker kill "$app" >/dev/null
wait "$sender" "$holder" || :
same "send during kill" 000 "$(cat "$tmp/result")"
until_sql "SELECT count(*) FROM pg_stat_activity WHERE usename = 'wallet_app'" 0
dc start app >/dev/null 2>&1
await /readyz 200
same "retry after kill" 201 "$(send alice binh 120000 "$key")"
same "ledger after retry" "2|2" "$(ledger)"
same "alice" 760000 "$(balance alice)"
same "binh" 1240000 "$(balance binh)"
pass "a killed app leaves the intent safe to retry with the same key"
