#!/bin/sh
# nexxo-fp: 06eb42df
# OPS-C2: a backup rebuilds the same ledger on an empty volume, and never replaces a live one.
. scripts/ops001/lib.sh
job() { dc run --rm -T bootstrap "$@"; }
# Independent digest over every decision, wallet and user, computed by the test.
digest() {
    sql "SELECT md5(string_agg(d::text, '|' ORDER BY d.seq)) FROM app.decisions d"
    sql "SELECT md5(string_agg(a::text, '|' ORDER BY a.id)) FROM app.accounts a"
    sql "SELECT md5(string_agg(u::text, '|' ORDER BY u.id)) FROM app.users u"
    sql "SELECT string_agg(version_id::text, ',' ORDER BY id) FROM migration.goose_db_version"
}
start
join alice
join binh
key=$(uuid4)
same "send" 201 "$(send alice binh 120000 "$key")"
id=$(field id "$tmp/alice.body")
denied=$(uuid4)
same "denied send" 422 "$(send alice binh 900000 "$denied")"
digest >"$tmp/before"
job backup.sh >"$tmp/wallet.dump" 2>"$tmp/job.log" || { cat "$tmp/job.log" >&2; fail "backup"; }
[ -s "$tmp/wallet.dump" ] || fail "backup is empty"
digest >"$tmp/after"
cmp -s "$tmp/before" "$tmp/after" || fail "backup changed the ledger"

same "later send" 201 "$(send binh alice 1 "$(uuid4)")"
digest >"$tmp/live"
if job restore.sh <"$tmp/wallet.dump" >/dev/null 2>&1; then fail "restore replaced a database in use"; fi
digest >"$tmp/after"
cmp -s "$tmp/live" "$tmp/after" || fail "refused restore changed the ledger"
pass "restore refuses a database that already holds a wallet"

# The volume belongs to this random test project.
dc down -v --timeout 20 >/dev/null 2>&1
dc up -d --wait db >/dev/null 2>&1 || fail "empty database"
job bootstrap.sh >/dev/null 2>&1 || fail "bootstrap"
size=$(wc -c <"$tmp/wallet.dump")
# The first cut damages the table of contents. The second leaves it whole and
# loses only the end of the data, after most statements could already have run.
for keep in $((size * 2 / 3)) $((size - 100)); do
    head -c "$keep" "$tmp/wallet.dump" >"$tmp/cut.dump"
    if job restore.sh <"$tmp/cut.dump" >/dev/null 2>&1; then fail "a backup cut to $keep of $size bytes was accepted"; fi
    same "objects after a cut to $keep of $size bytes" 0 \
        "$(sql "SELECT count(*) FROM pg_class WHERE relnamespace = to_regnamespace('app')")"
done
job restore.sh <"$tmp/wallet.dump" >"$tmp/job.log" 2>&1 || { tail -20 "$tmp/job.log" >&2; fail "restore"; }
digest >"$tmp/after"
cmp -s "$tmp/before" "$tmp/after" || fail "restored ledger differs from the backup"
pass "an empty volume gets exactly the backed up ledger, or nothing"

# Transfers after the backup are gone. Look at the ledger before accepting writes.
export WALLET_WRITES=stopped
start
same "send during inspection" 503 "$(send alice binh 120000 "$key")"
digest >"$tmp/after"
cmp -s "$tmp/before" "$tmp/after" || fail "the ledger changed during inspection"
unset WALLET_WRITES
start
code=$(curl --noproxy '*' -s --max-time 5 -b "$tmp/alice" -o /dev/null -w '%{http_code}' "$origin/v1/me")
same "session from before the restore" 401 "$code"
for name in alice binh; do
    same "sign in $name" 200 "$(post "$name" /v1/login "{\"handle\":\"$name\",\"password\":\"synthetic demo passphrase\"}")"
done
same "alice" 880000 "$(balance alice)"
same "binh" 1120000 "$(balance binh)"
same "replay" 201 "$(send alice binh 120000 "$key")"
same "replayed receipt" "$id" "$(field id "$tmp/alice.body")"
same "replayed denial" 422 "$(send alice binh 900000 "$denied")"
same "ledger after replays" "2|2" "$(ledger)"
same "new send" 201 "$(send binh alice 20000 "$(uuid4)")"
join chi
same "ledger in use" "3|3" "$(ledger)"
same "new balance" 900000 "$(balance alice)"
pass "the restored wallet serves, replays and accepts new transfers"
