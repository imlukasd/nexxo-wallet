#!/bin/sh
# nexxo-fp: 178d9c7e
# OPS-B4: an operator can keep writes off across restarts while users still read.
. scripts/ops001/lib.sh
start
join alice
join binh
key=$(uuid4)
same "send before the hold" 201 "$(send alice binh 10000 "$key")"
held() {
    same "$1: send" 503 "$(send alice binh 10000 "$(uuid4)")"
    same "$1: signup" 503 "$(signup chi)"
    same "$1: ledger" "2|1" "$(ledger)"
    same "$1: balance" 1010000 "$(balance binh)"
    # Readiness stays green: a deliberate read-only service must keep its traffic.
    same "$1: readiness" 200 "$(status /readyz)"
}
export WALLET_WRITES=stopped
dc up -d app >/dev/null 2>&1 || fail "start with writes stopped"
await /readyz 200
held "on start"
dc restart app >/dev/null 2>&1
await /readyz 200
held "after restart"
pass "writes stay stopped across a restart and reads continue"

# Reading a damaged wallet during the hold is expected and must not cut off readers.
sql "DELETE FROM app.decisions WHERE kind = 'seed' AND credit = '$(cat "$tmp/alice.id")'" >/dev/null
same "damaged wallet read" 500 "$(curl --noproxy '*' -s --max-time 5 -b "$tmp/alice" -o /dev/null -w '%{http_code}' \
    -H "X-Actor-ID: $(cat "$tmp/alice.id")" "$origin/v1/wallet")"
same "readiness with known damage" 200 "$(status /readyz)"
same "other balance" 1010000 "$(balance binh)"
dc logs --no-color --no-log-prefix app >"$tmp/app.log"
grep -q '"level":"WARN","msg":"writes stopped by WALLET_WRITES"' "$tmp/app.log" || fail "no startup notice"
grep -q '"level":"ERROR","msg":"writes stopped","request_id"' "$tmp/app.log" || fail "no alarm for the damage"
pass "known damage is logged without failing readiness"
