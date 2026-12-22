#!/bin/sh
# nexxo-fp: dff96f7f
# OPS-A1: a fresh copy starts with one command and keeps the ledger across a restart.
. scripts/ops001/lib.sh
start
app=$(dc ps -q app)
db=$(dc ps -q db)

same "web page" 200 "$(status /)"
asset=$(curl --noproxy '*' -s "$origin/" | grep -o '/assets/[^"]*\.js' | head -1)
[ -n "$asset" ] || fail "page has no script"
same "web asset" 200 "$(status "$asset")"

same "app published only on loopback" 127.0.0.1 \
    "$(docker inspect -f '{{range .HostConfig.PortBindings}}{{range .}}{{.HostIp}} {{end}}{{end}}' "$app" | xargs)"
same "database published ports" "" \
    "$(docker inspect -f '{{range .HostConfig.PortBindings}}{{range .}}{{.HostPort}} {{end}}{{end}}' "$db" | xargs)"
user=$(docker inspect -f '{{.Config.User}}' "$app")
case "$user" in ''|0|0:*|root|root:*) fail "app runs as root" ;; esac
if docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}{{range .Mounts}}{{println .Source .Destination}}{{end}}' "$app" |
    grep -Eiq 'postgres_password|wallet_migrator|superuser|owner'; then
    fail "app container receives migration or superuser settings"
fi
same "database login of the app" wallet_app \
    "$(sql "SELECT string_agg(DISTINCT usename, ',') FROM pg_stat_activity WHERE client_addr IS NOT NULL")"
pass "loopback only, non-root, runtime login only"

join alice
join binh
key=$(uuid4)
same "send" 201 "$(send alice binh 120000 "$key")"
id=$(field id "$tmp/alice.body")
[ -n "$id" ] || fail "receipt has no ID"
check() {
    same "$1: alice" 880000 "$(balance alice)"
    same "$1: binh" 1120000 "$(balance binh)"
    same "$1: ledger" "2|1" "$(ledger)"
}
check "before restart"
dc down --timeout 20 >/dev/null 2>&1
start
check "after down and up"
same "replay" 201 "$(send alice binh 120000 "$key")"
same "replayed receipt" "$id" "$(field id "$tmp/alice.body")"
check "after replay"
pass "880000 / 1120000 and one send survive down and up"
