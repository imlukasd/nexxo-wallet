#!/bin/sh
# nexxo-fp: 4739271e
# Shared by the OPS-001 checks. Source from the repository root on Linux or WSL.
# Each run gets its own Compose project, port, image, volume and copy of the
# checkout, so checks can run in parallel and never touch another project.
set -eu
[ -f compose.yaml ] || { echo "FAIL missing compose.yaml: one command cannot start the wallet" >&2; exit 1; }

project=ops001$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')
WALLET_HTTP_PORT=$((20000 + $(od -An -N2 -tu2 /dev/urandom) % 10000))
WALLET_IMAGE=$project
export WALLET_HTTP_PORT WALLET_IMAGE
origin=http://localhost:$WALLET_HTTP_PORT
tmp=$(mktemp -d)
dc() { docker compose -p "$project" -f "$tmp/src/compose.yaml" "$@"; }
cleanup() {
    status=$?
    trap - EXIT
    if [ "$status" -ne 0 ]; then dc logs --no-color --tail 15 app migrate bootstrap >&2 2>/dev/null || :; fi
    # The project name is random and owned by this run, so its volume is too.
    dc down -v --timeout 20 >/dev/null 2>&1 || :
    docker image rm "$WALLET_IMAGE" "$WALLET_IMAGE-migrate" >/dev/null 2>&1 || :
    rm -rf -- "$tmp"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

# Copy only files a clone would contain. Ignored local builds must not help.
mkdir "$tmp/src"
git ls-files -co --exclude-standard | tar -cf - -T - | tar -xf - -C "$tmp/src"

fail() { echo "FAIL $*" >&2; exit 1; }
pass() { echo "PASS $*"; }
same() { [ "$2" = "$3" ] || fail "$1: expected $2, got $3"; }
up() { dc up --build -d >"$tmp/up.log" 2>&1; }
start() { up || { tail -20 "$tmp/up.log" >&2; fail "compose up"; }; await /readyz 200; }
status() { curl --noproxy '*' -s --max-time 5 -o /dev/null -w '%{http_code}' "$origin$1" || :; }
await() {
    i=0
    until [ "$(status "$1")" = "$2" ]; do
        i=$((i + 1))
        [ "$i" -lt 60 ] || fail "$1 did not reach $2, last $(status "$1")"
        sleep 0.5
    done
}
# Independent observer as the database superuser, over the container socket.
sql() { dc exec -T db psql -XqAt -U postgres -d wallet -v ON_ERROR_STOP=1 -c "$1"; }
ledger() { sql "SELECT count(*) FILTER (WHERE kind='seed') || '|' || count(*) FILTER (WHERE kind='send') FROM app.decisions"; }
uuid4() { sed 's/^\(.\{14\}\)./\14/; s/^\(.\{19\}\)./\1a/' /proc/sys/kernel/random/uuid; }
field() { sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p" "$2"; }

# post <jar> <path> <json> [curl args] prints the status. The body goes to $tmp/<jar>.body.
post() {
    jar=$1 path=$2 data=$3
    shift 3
    curl --noproxy '*' -s --max-time 15 -b "$tmp/$jar" -c "$tmp/$jar" -o "$tmp/$jar.body" -w '%{http_code}' \
        -H "Origin: $origin" -H 'X-Wallet-Request: 1' -H 'Content-Type: application/json' \
        "$@" -d "$data" "$origin$path" || :
}
signup() { post "$1" /v1/signup "{\"handle\":\"$1\",\"password\":\"synthetic demo passphrase\"}"; }
join() {
    same "signup $1" 201 "$(signup "$1")"
    field id "$tmp/$1.body" >"$tmp/$1.id"
    same "PIN of $1" 204 "$(post "$1" /v1/pin '{"password":"synthetic demo passphrase","pin":"482915"}' \
        -H "X-Actor-ID: $(cat "$tmp/$1.id")")"
}
# send <from> <to> <amount> <key>
send() {
    post "$1" /v1/transfers "{\"to\":\"$2\",\"amount\":\"$3\",\"pin\":\"482915\"}" \
        -H "X-Actor-ID: $(cat "$tmp/$1.id")" -H "Idempotency-Key: $4"
}
balance() {
    curl --noproxy '*' -s --max-time 5 -b "$tmp/$1" -H "X-Actor-ID: $(cat "$tmp/$1.id")" \
        -o "$tmp/$1.wallet" "$origin/v1/wallet" || :
    field balance "$tmp/$1.wallet"
}
