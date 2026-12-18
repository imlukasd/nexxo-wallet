#!/bin/sh
# nexxo-fp: ee103f9f
# Run from the repository root. Only local Unix sockets inside a disposable container.
set -eu
image=$(awk '/image: postgres:/ {print $2; exit}' compose.dev.yaml)
case "$image" in postgres:*@sha256:*) ;; *) echo "Expected pinned PostgreSQL image" >&2; exit 1 ;; esac
goose=$(command -v goose) || { echo "Missing goose on PATH" >&2; exit 1; }
go version -m "$goose" | awk '
    $1=="mod" && $2=="github.com/pressly/goose/v3" && $3=="v3.30.2" { version=1 }
    $2=="CGO_ENABLED=0" { static=1 }
    END { exit !(version && static) }
' || { echo "Expected static Goose v3.30.2" >&2; exit 1; }

tmp=$(mktemp -d)
trap 'rm -f "$tmp/money.test" "$tmp/goose"; rmdir "$tmp"' EXIT
cp "$goose" "$tmp/goose"
CGO_ENABLED=0 go test -mod=readonly -c -o "$tmp/money.test" ./test/money
tar -cf - db -C "$tmp" money.test goose |
docker run --rm -i --network none --user postgres --entrypoint sh "$image" -ec '
    cd "$(mktemp -d)"
    tar -xf -
    initdb -D data -A trust -E UTF8 --no-locale >/dev/null
    pg_ctl -D data -l server.log -o "-k /tmp -c listen_addresses=" -w start >/dev/null
    MONEY001_ISOLATED_PG=1 ./money.test -test.v -test.timeout=60s
'
