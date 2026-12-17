#!/bin/sh
# nexxo-fp: f99f9dc4
# Run from the repository root on Linux with a static Goose v3.30.2 on PATH.
# No host database, published port, persistent volume or real credentials.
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
trap 'rm -f "$tmp/users.test" "$tmp/goose"; rmdir "$tmp"' EXIT
cp "$goose" "$tmp/goose"
CGO_ENABLED=0 go test -mod=readonly -c -o "$tmp/users.test" ./scripts/db001
tar -cf - db -C "$tmp" users.test goose |
docker run --rm -i --network none --user postgres --entrypoint sh "$image" -ec '
    cd "$(mktemp -d)"
    tar -xf -
    initdb -D data -A trust -E UTF8 --no-locale >/dev/null
    pg_ctl -D data -l server.log -o "-k /tmp -c listen_addresses=" -w start >/dev/null
    DB001_ISOLATED_PG=1 ./users.test -test.v -test.timeout=45s
'
