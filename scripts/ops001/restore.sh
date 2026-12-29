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
    # Owners and every grant on tables, columns and functions.
    sql "WITH objects AS (
            SELECT oid::regclass::text AS name, relowner AS owner, COALESCE(relacl, acldefault('r', relowner)) AS acl
            FROM pg_class WHERE relnamespace IN ('app'::regnamespace, 'migration'::regnamespace) AND relkind IN ('r', 'v')
            UNION ALL SELECT attrelid::regclass || '.' || attname, 0, attacl
            FROM pg_attribute WHERE attrelid::regclass::text LIKE 'app.%' AND attacl IS NOT NULL
            UNION ALL SELECT oid::regprocedure::text, proowner, COALESCE(proacl, acldefault('f', proowner))
            FROM pg_proc WHERE pronamespace = 'app'::regnamespace)
        SELECT count(*) || md5(string_agg(concat_ws(' ', name, owner::regrole, grantee::regrole, privilege_type), '|'
            ORDER BY name, grantee, privilege_type)) FROM objects, aclexplode(acl)"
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

same "later send" 201 "$(send binh alice 10000 "$(uuid4)")"
digest >"$tmp/live"
if job restore.sh <"$tmp/wallet.dump" >/dev/null 2>&1; then fail "restore replaced a database in use"; fi
digest >"$tmp/after"
cmp -s "$tmp/live" "$tmp/after" || fail "refused restore changed the ledger"
pass "restore refuses a database that already holds a wallet"
# A complete archive of a damaged ledger, for the refusal below.
sql "DELETE FROM app.decisions WHERE kind = 'seed' AND credit = '$(cat "$tmp/binh.id")'" >/dev/null
job backup.sh >"$tmp/damaged.dump" 2>/dev/null || fail "damaged backup"
# The ledger is whole here and only a stored balance is wrong.
sql "INSERT INTO app.decisions (kind, debit, credit, amount, outcome)
    SELECT 'seed', '00000000-0000-0000-0000-000000000000', id, 1000000, 'posted' FROM app.users WHERE handle = 'binh';
    UPDATE app.accounts SET balance = balance - 999999 WHERE id = '$(cat "$tmp/binh.id")'" >/dev/null
job backup.sh >"$tmp/drifted.dump" 2>/dev/null || fail "drifted backup"
# REST-01: balances match the entries in both of these, which are still wrong.
sql "UPDATE app.accounts SET balance = balance - 1 WHERE id = '$(cat "$tmp/binh.id")'" >/dev/null
entry="INSERT INTO app.decisions (kind, debit, credit, k, target, amount, outcome) VALUES"
sql "INSERT INTO app.users (handle, password_phc) VALUES ('chi', 'synthetic');
    $entry ('send', '$(cat "$tmp/binh.id")', (SELECT id FROM app.users WHERE handle = 'chi'), gen_random_uuid(), 'alice', 5, 'posted')" >/dev/null
job backup.sh >"$tmp/misdirected.dump" 2>/dev/null || fail "misdirected backup"
sql "DELETE FROM app.decisions WHERE amount = 5;
    UPDATE app.accounts AS a SET balance = (SELECT sum(CASE side WHEN 'credit' THEN amount ELSE -amount END)
        FROM app.postings WHERE account_id = a.id) WHERE owner_id IS NOT NULL;
    ALTER TABLE app.decisions DISABLE TRIGGER apply_posting;
    $entry ('send', '$(cat "$tmp/alice.id")', '$(cat "$tmp/binh.id")', gen_random_uuid(), 'binh', 999999, 'posted'),
        ('send', '$(cat "$tmp/binh.id")', '$(cat "$tmp/alice.id")', gen_random_uuid(), 'alice', 999999, 'posted');
    ALTER TABLE app.decisions ENABLE TRIGGER apply_posting" >/dev/null
job backup.sh >"$tmp/overdrawn.dump" 2>/dev/null || fail "overdrawn backup"

# The volume belongs to this random test project.
empty() {
    dc down -v --timeout 20 >/dev/null 2>&1
    dc up -d --wait db >/dev/null 2>&1 || fail "empty database"
    job bootstrap.sh >/dev/null 2>&1 || fail "bootstrap"
}
empty
if job backup.sh >/dev/null 2>&1; then fail "a database without a wallet was backed up"; fi
size=$(wc -c <"$tmp/wallet.dump")
# The first cut damages the table of contents. The second leaves it whole and
# loses only the end of the data, after most statements could already have run.
for keep in $((size * 2 / 3)) $((size - 100)); do
    head -c "$keep" "$tmp/wallet.dump" >"$tmp/cut.dump"
    if job restore.sh <"$tmp/cut.dump" >/dev/null 2>&1; then fail "a backup cut to $keep of $size bytes was accepted"; fi
    same "objects after a cut to $keep of $size bytes" 0 \
        "$(sql "SELECT count(*) FROM pg_class WHERE relnamespace = to_regnamespace('app')")"
done
if job restore.sh <"$tmp/damaged.dump" >/dev/null 2>&1; then fail "a ledger without a seed was accepted"; fi
if job restore.sh <"$tmp/drifted.dump" >"$tmp/job.log" 2>&1; then fail "a balance that differs from the ledger was accepted"; fi
grep -q 'restored balances differ from the ledger' "$tmp/job.log" || fail "drift was refused for another reason"
for fault in misdirected:recipient overdrawn:overdraft; do
    if job restore.sh <"$tmp/${fault%:*}.dump" >"$tmp/job.log" 2>&1; then fail "a ${fault%:*} ledger was accepted"; fi
    grep -q "${fault#*:}=1" "$tmp/job.log" || fail "a ${fault%:*} ledger was refused for another reason"
done
same "objects after a damaged ledger" 0 "$(sql "SELECT count(*) FROM pg_class WHERE relnamespace = to_regnamespace('app')")"

# The database can gain a wallet between the first check and the last statement.
{
    until [ -f "$tmp/continue" ]; do
        [ -d "$tmp" ] || exit 1 # The test already failed and cleaned up.
        sleep 0.1
    done
    cat "$tmp/wallet.dump"
} | dc run --rm -T --name "$project-late" bootstrap restore.sh >/dev/null 2>&1 &
late=$!
i=0
until docker exec "$project-late" sh -c 'ls /tmp/*/dump' >/dev/null 2>&1; do
    i=$((i + 1))
    [ "$i" -lt 100 ] || fail "restore never waited for its input"
    sleep 0.1
done
dc run --rm -T migrate >/dev/null 2>&1 || fail "migration during restore"
sql "INSERT INTO app.users (handle, password_phc) VALUES ('newcomer', 'synthetic')" >/dev/null
touch "$tmp/continue"
if wait "$late"; then fail "restore replaced a wallet created after its check"; fi
same "newcomer" 1 "$(sql "SELECT count(*) FROM app.users WHERE handle = 'newcomer'")"
pass "a wallet created during the restore survives"

empty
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

# A backup taken before stored balances existed restores first and migrates after.
empty
dc run --rm -T --entrypoint sh migrate -c 'GOOSE_DRIVER=postgres GOOSE_DBSTRING=role=wallet_owner \
    goose -dir db -table migration.goose_db_version up-to 3' >/dev/null 2>&1 || fail "old schema"
sql "INSERT INTO app.users (handle, password_phc) VALUES ('minh', 'synthetic'), ('lan', 'synthetic')" >/dev/null
sql "SELECT app.send(id, gen_random_uuid(), 'lan', 250000) FROM app.users WHERE handle = 'minh'" >/dev/null
job backup.sh >"$tmp/old.dump" 2>/dev/null || fail "old backup"
empty
job restore.sh <"$tmp/old.dump" >"$tmp/job.log" 2>&1 || { tail -20 "$tmp/job.log" >&2; fail "restore of an old backup"; }
dc run --rm -T migrate >/dev/null 2>&1 || fail "migration after an old backup"
same "balances after an old backup" "lan 1250000,minh 750000" \
    "$(sql "SELECT string_agg(handle || ' ' || balance, ',' ORDER BY handle) FROM app.wallets JOIN app.users USING (id)")"
pass "a backup from before stored balances restores and migrates"
