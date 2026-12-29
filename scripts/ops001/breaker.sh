#!/bin/sh
# nexxo-fp: 15339e8b
# OPS-B2: one detected ledger fault stops signup and sends for everyone, inside the app.
. scripts/ops001/lib.sh
start
join alice
join binh
join chi
key=$(uuid4)
same "send before the fault" 201 "$(send chi binh 10000 "$key")"
sql "DELETE FROM app.decisions WHERE kind = 'seed' AND credit = '$(cat "$tmp/alice.id")'" >/dev/null
same "readiness before detection" 200 "$(status /readyz)"
ledger=$(ledger)
read_as() {
    curl --noproxy '*' -s --max-time 5 -b "$tmp/$1" -o "$tmp/$1.read" -w '%{http_code}' \
        -H "X-Actor-ID: $(cat "$tmp/$1.id")" -H "Idempotency-Key: $key" "$origin$2" || :
}
# Requests go straight to the app, as if the ingress ignored readiness.
stopped() {
    same "$1: other wallet sends" 503 "$(send binh chi 10000 "$(uuid4)")"
    same "$1: replay" 503 "$(send chi binh 10000 "$key")"
    same "$1: signup" 503 "$(signup dora)"
    same "$1: error body" '{"error":"unavailable"}' "$(cat "$tmp/dora.body")"
    same "$1: users" 3 "$(sql "SELECT count(*) FROM app.users")"
    same "$1: ledger" "$ledger" "$(ledger)"
    same "$1: readiness" 503 "$(status /readyz)"
    same "$1: liveness" 200 "$(status /healthz)"
    same "$1: other wallet reads" 1010000 "$(balance binh)"
    same "$1: receipt" 200 "$(read_as chi /v1/receipt)"
    same "$1: sign in" 200 "$(post binh /v1/login '{"handle":"binh","password":"synthetic demo passphrase"}')"
}
same "damaged wallet read" 500 "$(read_as alice /v1/wallet)"
stopped "after a read"
pass "a damaged wallet found by a read stops every write and keeps reads"

dc logs --no-color --no-log-prefix app >"$tmp/app.log"
same "alarm records" 1 "$(grep -c '"level":"ERROR","msg":"writes stopped","request_id":"[0-9a-f]\{32\}"' "$tmp/app.log")"
for route in /v1/transfers /v1/signup /readyz; do
    grep "\"route\":\"$route\"" "$tmp/app.log" | grep -q '"outcome":"writes_stopped"' || fail "no writes_stopped log for $route"
done
pass "one alarm, and each refusal is logged"

# STOP-01: the stop is saved. Nobody touches the damaged wallet after the restart.
dc restart app >/dev/null 2>&1
await /healthz 200
stopped "after a restart"
same "saved stop" 1 "$(sql "SELECT count(*) FROM app.write_stops WHERE cleared_at IS NULL")"
if dc run --rm -T migrate resume.sh >/dev/null 2>&1 </dev/null; then fail "writes reopened on a damaged ledger"; fi
stopped "after a refused resume"
pass "a restart keeps every write stopped"

# Forget the stop as the owner, to prove that a send finds the fault as well.
sql "UPDATE app.write_stops SET cleared_at = now()" >/dev/null
dc restart app >/dev/null 2>&1
await /readyz 200
same "damaged wallet sends" 500 "$(send alice binh 10000 "$(uuid4)")"
stopped "after a send"
pass "a damaged wallet found by a send stops every write again"
