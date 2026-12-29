#!/bin/sh
# nexxo-fp: e676aaa0
# OPS-B3: any extra write privilege closes the app, and passwords stay out of logs.
. scripts/ops001/lib.sh
start
join alice
# extra <name> <grant> <revoke>
extra() {
    sql "$2" >/dev/null
    ready=$(status /readyz)
    write=$(send alice nobody 10000 "$(uuid4)")
    sql "$3" >/dev/null
    same "$1: readiness" 503 "$ready"
    same "$1: transfer" 503 "$write"
    same "$1: repaired" 200 "$(status /readyz)"
    pass "$1 closes the app"
}
# Control: the view grant is a real way to rewrite the ledger, not a harmless one.
same "journal update reaches the ledger" 1 "$(sql "BEGIN; GRANT UPDATE ON app.journal TO wallet_app; SET LOCAL ROLE wallet_app;
    WITH changed AS (UPDATE app.journal SET amount = amount RETURNING 1) SELECT count(*) FROM changed; ROLLBACK" | grep -E '^[0-9]+$')"
extra "journal view update" "GRANT UPDATE ON app.journal TO wallet_app" "REVOKE UPDATE ON app.journal FROM wallet_app"
extra "decision column update" "GRANT UPDATE (amount) ON app.decisions TO wallet_app" "REVOKE UPDATE (amount) ON app.decisions FROM wallet_app"
extra "receipt view delete through PUBLIC" "GRANT DELETE ON app.receipts TO PUBLIC" "REVOKE DELETE ON app.receipts FROM PUBLIC"
extra "balance update" "GRANT UPDATE (balance) ON app.wallets TO wallet_app" "REVOKE UPDATE (balance) ON app.wallets FROM wallet_app"
extra "user update" "GRANT UPDATE (handle) ON app.users TO wallet_app" "REVOKE UPDATE (handle) ON app.users FROM wallet_app"
extra "version update" "GRANT UPDATE ON migration.goose_db_version TO wallet_app" "REVOKE UPDATE ON migration.goose_db_version FROM wallet_app"
extra "clearing a write stop" "GRANT UPDATE (cleared_at) ON app.write_stops TO wallet_app" "REVOKE UPDATE (cleared_at) ON app.write_stops FROM wallet_app"
extra "stop function revoked" "REVOKE EXECUTE ON FUNCTION app.stop_writes(text) FROM wallet_app" \
    "GRANT EXECUTE ON FUNCTION app.stop_writes(text) TO wallet_app"
extra "session update" "GRANT UPDATE (last_seen_at) ON app.sessions TO wallet_app" "REVOKE UPDATE (last_seen_at) ON app.sessions FROM wallet_app"
extra "password function revoked" "REVOKE EXECUTE ON FUNCTION app.change_password(bytea,integer,text,bytea) FROM wallet_app" \
    "GRANT EXECUTE ON FUNCTION app.change_password(bytea,integer,text,bytea) TO wallet_app"
extra "PIN tries update" "GRANT UPDATE (tries) ON app.transfer_pins TO wallet_app" "REVOKE UPDATE (tries) ON app.transfer_pins FROM wallet_app"
extra "PIN insert" "GRANT INSERT ON app.transfer_pins TO wallet_app" "REVOKE INSERT ON app.transfer_pins FROM wallet_app"
for name in 'set_pin(bytea,integer,text)' 'reserve_pin_try(uuid)' 'clear_pin_tries(uuid,integer,integer)'; do
    extra "app.$name revoked" "REVOKE EXECUTE ON FUNCTION app.$name FROM wallet_app" "GRANT EXECUTE ON FUNCTION app.$name TO wallet_app"
done
extra "shard update" "GRANT UPDATE (balance) ON app.balance_shards TO wallet_app" "REVOKE UPDATE (balance) ON app.balance_shards FROM wallet_app"
extra "marking a wallet" "GRANT INSERT ON app.busy_wallets TO wallet_app" "REVOKE INSERT ON app.busy_wallets FROM wallet_app"
extra "batch update" "GRANT UPDATE (total) ON app.batches TO wallet_app" "REVOKE UPDATE (total) ON app.batches FROM wallet_app"
extra "batch line insert" "GRANT INSERT ON app.batch_lines TO wallet_app" "REVOKE INSERT ON app.batch_lines FROM wallet_app"
extra "batch receipt view delete" "GRANT DELETE ON app.batch_receipts TO wallet_app" "REVOKE DELETE ON app.batch_receipts FROM wallet_app"
extra "batch function revoked" "REVOKE EXECUTE ON FUNCTION app.send_batch(uuid,uuid,text[],bigint[],integer) FROM wallet_app" \
    "GRANT EXECUTE ON FUNCTION app.send_batch(uuid,uuid,text[],bigint[],integer) TO wallet_app"
extra "agent token insert" "GRANT INSERT ON app.agent_tokens TO wallet_app" "REVOKE INSERT ON app.agent_tokens FROM wallet_app"
extra "agent connection delete" "GRANT DELETE ON app.agent_connections TO wallet_app" "REVOKE DELETE ON app.agent_connections FROM wallet_app"
for name in 'create_agent_token(bytea,integer,bytea,text)' 'revoke_agent_token(bytea,uuid)'; do
    extra "app.$name revoked" "REVOKE EXECUTE ON FUNCTION app.$name FROM wallet_app" "GRANT EXECUTE ON FUNCTION app.$name TO wallet_app"
done
extra "intent expiry update" "GRANT UPDATE (expires_at) ON app.intents TO wallet_app" "REVOKE UPDATE (expires_at) ON app.intents FROM wallet_app"
extra "intent line insert" "GRANT INSERT ON app.intent_lines TO wallet_app" "REVOKE INSERT ON app.intent_lines FROM wallet_app"
for name in 'claim_intent(uuid,uuid,text[],bigint[])' 'dismiss_intent(uuid,uuid)'; do
    extra "app.$name revoked" "REVOKE EXECUTE ON FUNCTION app.$name FROM wallet_app" "GRANT EXECUTE ON FUNCTION app.$name TO wallet_app"
done
extra "create in public" "GRANT CREATE ON SCHEMA public TO wallet_app" "REVOKE CREATE ON SCHEMA public FROM wallet_app"
extra "ledger trigger" "GRANT TRIGGER ON app.decisions TO wallet_app" "REVOKE TRIGGER ON app.decisions FROM wallet_app"
# The privilege functions ignore rights that need an explicit SET ROLE.
sql "CREATE ROLE helper; GRANT USAGE ON SCHEMA app TO helper; GRANT UPDATE ON app.decisions TO helper" >/dev/null
extra "writer role behind SET ROLE" "GRANT helper TO wallet_app WITH INHERIT FALSE, SET TRUE" "REVOKE helper FROM wallet_app"
extra "superuser runtime" "ALTER ROLE wallet_app SUPERUSER" "ALTER ROLE wallet_app NOSUPERUSER"
extra "transfer function revoked" "REVOKE EXECUTE ON FUNCTION app.send(uuid,uuid,text,bigint,integer) FROM wallet_app" \
    "GRANT EXECUTE ON FUNCTION app.send(uuid,uuid,text,bigint,integer) TO wallet_app"

# A server that logs every statement must not record the role passwords.
sql "ALTER SYSTEM SET log_statement = 'all'" >/dev/null
sql "SELECT pg_reload_conf()" >/dev/null
sleep 1
sql "SELECT 'logging marker'" >/dev/null
dc run --rm bootstrap bootstrap.sh >/dev/null 2>&1 || fail "bootstrap rerun"
dc logs --no-color >"$tmp/all.log" 2>&1
grep -q "statement: SELECT 'logging marker'" "$tmp/all.log" ||
    fail "statement logging was not active"
for secret in local-demo-app local-demo-agent local-demo-migrator local-demo-superuser 'synthetic demo passphrase' 482915; do
    if grep -Fq "$secret" "$tmp/all.log"; then fail "a password appears in the logs"; fi
done
pass "no password in any container log"
