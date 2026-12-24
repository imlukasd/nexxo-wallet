#!/bin/sh
# nexxo-fp: 9285bdd0
# Run from the repo root on Linux. No host port, persistent volume or external DB.
set -eu
image=$(awk '/image: postgres:/ {print $2; exit}' compose.dev.yaml)
case "$image" in postgres:*@sha256:*) ;; *) echo "Expected pinned PostgreSQL image" >&2; exit 1 ;; esac
tmp=$(mktemp -d)
trap 'rm -f "$tmp/auth.test"; rmdir "$tmp"' EXIT
CGO_ENABLED=0 go test -mod=readonly -c -o "$tmp/auth.test" ./test/auth
tar -cf - db/003_auth.sql db/007_sessions.sql db/009_transfer_pins.sql -C "$tmp" auth.test |
docker run --rm -i --network none --user postgres --entrypoint sh "$image" -ec '
    cd "$(mktemp -d)"
    tar -xf -
    initdb -D data -A trust -E UTF8 --no-locale >/dev/null
    pg_ctl -D data -l server.log -o "-k /tmp -h \"\"" -w start >/dev/null
    AUTH_ISOLATED_PG=1 ./auth.test -test.v -test.timeout=45s
'
