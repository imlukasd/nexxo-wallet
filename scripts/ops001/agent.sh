#!/bin/sh
# nexxo-fp: a8831fff
# AGENT-02: one command starts the assistant's door too, its login is bounded, and a restored backup revives no token.
. scripts/ops001/lib.sh
start
join alice
join binh
same "send" 201 "$(send alice binh 120000 "$(uuid4)")"
connect() {
    same "token of $1" 201 "$(post "$1" /v1/agent-tokens '{"password":"synthetic demo passphrase","name":"Claude"}' \
        -H "X-Actor-ID: $(cat "$tmp/$1.id")")"
    field token "$tmp/$1.body"
}
# ask <token> prints the status. The body goes to $tmp/answer.
ask() {
    curl --noproxy '*' -s --max-time 5 -o "$tmp/answer" -w '%{http_code}' -H "Authorization: Bearer $1" \
        -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -H 'Mcp-Protocol-Version: 2025-11-25' \
        -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_balance","arguments":{}}}' "$origin/mcp" || :
}
token=$(connect alice)
same "answer" 200 "$(ask "$token")"
grep -q '"balance":"880000"' "$tmp/answer" || fail "the balance is missing: $(cat "$tmp/answer")"
pass "the assistant reads the balance on the composed stack"

# Limits that hold even if the application forgets its own. Two images overlap in a deployment, each with 4 connections.
same "bounded role" "8|3s" "$(sql "SELECT rolconnlimit || '|' || (SELECT split_part(s, '=', 2) FROM unnest(rolconfig) AS s
    WHERE s LIKE 'statement_timeout=%') FROM pg_roles WHERE rolname = 'wallet_agent'")"
pass "the role has its own connection and time limits"

dc run --rm -T bootstrap backup.sh >"$tmp/wallet.dump" 2>/dev/null || fail "backup"
dc down -v --timeout 20 >/dev/null 2>&1
dc up -d --wait db >/dev/null 2>&1 || fail "empty database"
dc run --rm -T bootstrap bootstrap.sh >/dev/null 2>&1 || fail "bootstrap"
dc run --rm -T bootstrap restore.sh <"$tmp/wallet.dump" >"$tmp/job.log" 2>&1 || { tail -20 "$tmp/job.log" >&2; fail "restore"; }
same "tokens after a restore" 0 "$(sql "SELECT count(*) FROM app.agent_tokens")"
start
same "old token after a restore" 401 "$(ask "$token")"
same "sign in" 200 "$(post alice /v1/login '{"handle":"alice","password":"synthetic demo passphrase"}')"
same "new token after a restore" 200 "$(ask "$(connect alice)")"
pass "a restored backup revives no token"

dc logs --no-color >"$tmp/all.log" 2>&1
for secret in local-demo-agent "$token" 'synthetic demo passphrase'; do
    if grep -Fq "$secret" "$tmp/all.log"; then fail "a secret appears in the logs"; fi
done
pass "no secret in any container log"
