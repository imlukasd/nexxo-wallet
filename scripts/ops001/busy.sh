#!/bin/sh
# nexxo-fp: 7223a67f
# HOT-02: money in the shards of a busy wallet is checked, repaired, backed up
# and restored like money in its row.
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
row() { sql "SELECT balance FROM app.accounts WHERE id = '$shop'"; }
sharded() { sql "SELECT sum(balance) FROM app.balance_shards WHERE wallet = '$shop'"; }
digest() {
    sql "SELECT md5(string_agg(s::text, '|' ORDER BY s.wallet, s.shard)) FROM app.balance_shards s"
    sql "SELECT md5(string_agg(b::text, '|' ORDER BY b.wallet)) FROM app.busy_wallets b"
    sql "SELECT md5(string_agg(d::text, '|' ORDER BY d.seq)) FROM app.decisions d"
}
start
for name in alice binh shop; do join "$name"; done
shop=$(cat "$tmp/shop.id")

same "mark a wallet" 0 "$(job mark-busy.sh shop 16)"
for wrong in "nobody 16" "shop 65" "shop -1" "shop many" "shop"; do
    # shellcheck disable=SC2086
    [ "$(job mark-busy.sh $wrong)" != 0 ] || fail "mark-busy.sh accepted: $wrong"
done
same "shards" 16 "$(sql "SELECT count(*) FROM app.balance_shards")"
same "alice pays" 201 "$(send alice shop 120000 "$(uuid4)")"
same "binh pays" 201 "$(send binh shop 70000 "$(uuid4)")"
same "balance" 1190000 "$(balance shop)"
same "wallet row" 1000000 "$(row)"
same "money in shards" 190000 "$(sharded)"
same "clean ledger" 0 "$(job reconcile.sh)"
same "stops on a clean ledger" 0 "$(stops)"
pass "the owner marks a wallet, and its shards count in the ledger check"

# The documented repair itself, so the guide cannot go stale.
repair=$(awk '/^```/ { inside = ($0 == "```sql"); next } inside' docs/local-development.md)
case "$repair" in *"UPDATE app.accounts"*) ;; *) fail "the guide has no repair" ;; esac
sql "UPDATE app.balance_shards SET balance = balance + 1
    WHERE (wallet, shard) = (SELECT wallet, shard FROM app.balance_shards ORDER BY balance DESC LIMIT 1)" >/dev/null
same "changed shard: exit" 1 "$(job reconcile.sh)"
same "changed shard: wallets" 1 "$(count balance)"
same "changed shard: stops" 1 "$(stops)"
same "changed shard: transfer" 503 "$(send alice binh 10000 "$(uuid4)")"
same "changed shard: early resume" 1 "$(job resume.sh)"
sql "BEGIN; SET LOCAL ROLE wallet_owner; $repair COMMIT" >/dev/null
same "repaired: resume" 0 "$(job resume.sh)"
dc restart app >/dev/null 2>&1
await /readyz 200
same "repaired: balance" 1190000 "$(balance shop)"
same "repaired: transfer" 201 "$(send alice shop 10000 "$(uuid4)")"
same "repaired: ledger" 0 "$(job reconcile.sh)"
pass "a changed shard stops writes, and the documented repair counts no money twice"

# A payment to a shard that is gone stops all writes. The check finds it first.
sql "UPDATE app.busy_wallets SET shards = 17" >/dev/null
same "missing shard: exit" 1 "$(job reconcile.sh)"
same "missing shard: wallets" 1 "$(count shards)"
same "missing shard: early resume" 1 "$(job resume.sh)"
same "missing shard: mark again" 0 "$(job mark-busy.sh shop 17)"
same "missing shard: resume" 0 "$(job resume.sh)"
dc restart app >/dev/null 2>&1
await /readyz 200
pass "a missing shard is found before a payment needs it"

[ "$(sharded)" -gt 0 ] || fail "no money in shards before the backup"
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
cmp -s "$tmp/before" "$tmp/after" || fail "restored shards differ from the backup"
start
for name in alice shop; do
    same "sign in $name" 200 "$(post "$name" /v1/login "{\"handle\":\"$name\",\"password\":\"synthetic demo passphrase\"}")"
done
same "restored balance" 1200000 "$(balance shop)"
before=$(row)
same "send after the restore" 201 "$(send alice shop 10000 "$(uuid4)")"
same "the wallet is still busy" "$before" "$(row)"
same "ledger after the restore" 0 "$(job reconcile.sh)"
pass "a backup keeps the money in shards and the mark"

# A backup from before shards existed restores first and migrates after.
empty
dc run --rm -T --entrypoint sh migrate -c 'GOOSE_DRIVER=postgres GOOSE_DBSTRING=role=wallet_owner \
    goose -dir db -table migration.goose_db_version up-to 10' >/dev/null 2>&1 || fail "old schema"
sql "INSERT INTO app.users (handle, password_phc) VALUES ('minh', 'synthetic'), ('shop', 'synthetic')" >/dev/null
sql "SELECT app.send(id, gen_random_uuid(), 'shop', 250000) FROM app.users WHERE handle = 'minh'" >/dev/null
admin backup.sh >"$tmp/old.dump" 2>/dev/null || fail "old backup"
empty
admin restore.sh <"$tmp/old.dump" >"$tmp/job.log" 2>&1 || fail "restore of an old backup: $(tail -20 "$tmp/job.log")"
same "migration after an old backup" 0 "$(job migrate.sh)"
same "ledger after an old backup" 0 "$(job reconcile.sh)"
same "mark after an old backup" 0 "$(job mark-busy.sh shop 16)"
sql "SELECT app.send(id, gen_random_uuid(), 'shop', 50000) FROM app.users WHERE handle = 'minh'" >/dev/null
same "money in shards after an old backup" 50000 "$(sql "SELECT sum(balance) FROM app.balance_shards")"
same "shop after an old backup" 1300000 "$(sql "SELECT balance FROM app.wallets JOIN app.users USING (id) WHERE handle = 'shop'")"
same "ledger with shards after an old backup" 0 "$(job reconcile.sh)"
pass "a backup from before shards restores, migrates and can be marked"
