#!/bin/sh
# nexxo-fp: 290a37cc
# Measure payments to an ordinary and a busy wallet on disposable PostgreSQL.
# Not a check: speed depends on the machine. One round takes about 35 s.
# Usage, from the repository root on Linux or WSL: sh test/hot/measure.sh [rounds]
set -eu
image=$(awk '/image: postgres:/ {print $2; exit}' compose.dev.yaml)
goose=$(command -v goose) || { echo "Missing goose on PATH" >&2; exit 1; }
tmp=$(mktemp -d)
trap 'rm -f "$tmp/measure" "$tmp/goose"; rmdir "$tmp"' EXIT
cp "$goose" "$tmp/goose"
CGO_ENABLED=0 go build -mod=readonly -o "$tmp/measure" ./test/hot/measure
tar -cf - db -C "$tmp" measure goose |
docker run --rm -i --network none --user postgres --entrypoint sh "$image" -ec '
    cd "$(mktemp -d)"
    tar -xf -
    initdb -D data -A trust -E UTF8 --no-locale >/dev/null
    pg_ctl -D data -l server.log -o "-k /tmp -h \"\" -c cluster_name=wallet_hot" -w start >/dev/null
    export PGHOST=/tmp
    psql -X -v ON_ERROR_STOP=1 -q <<SQL
CREATE ROLE wallet_owner NOLOGIN;
CREATE ROLE wallet_app LOGIN;
CREATE ROLE wallet_agent LOGIN;
CREATE DATABASE hot_base;
GRANT CREATE ON DATABASE hot_base TO wallet_owner;
\connect hot_base
CREATE SCHEMA migration AUTHORIZATION wallet_owner;
SQL
    GOOSE_DRIVER=postgres GOOSE_DBSTRING="host=/tmp sslmode=disable dbname=hot_base user=postgres role=wallet_owner" \
        ./goose -dir db -table migration.goose_db_version up >/dev/null 2>&1
    HOT_DISPOSABLE_PG=1 ./measure "$1"
' sh "${1:-1}"
