#!/bin/sh
# nexxo-fp: fa31857d
# Run from the repository root. Only the disposable container has a DB socket.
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
trap 'rm -f "$tmp/signup.test" "$tmp/goose"; rmdir "$tmp"' EXIT
cp "$goose" "$tmp/goose"
CGO_ENABLED=0 go test -mod=readonly -c -o "$tmp/signup.test" ./test/auth/signup
tar -cf - db -C "$tmp" signup.test goose |
docker run --rm -i --network none --user postgres --entrypoint sh "$image" -ec '
    cd "$(mktemp -d)"
    tar -xf -
    initdb -D data -A trust -E UTF8 --no-locale >/dev/null
    pg_ctl -D data -l server.log -o "-k /tmp -h \"\"" -w start >/dev/null
    export PGHOST=/tmp
    psql -X -v ON_ERROR_STOP=1 -q <<SQL
CREATE ROLE wallet_owner NOLOGIN;
CREATE ROLE wallet_migrator LOGIN NOINHERIT;
GRANT wallet_owner TO wallet_migrator WITH INHERIT FALSE, SET TRUE;
CREATE ROLE wallet_app LOGIN;
CREATE ROLE wallet_agent LOGIN;
CREATE DATABASE signup_base;
GRANT CREATE ON DATABASE signup_base TO wallet_owner;
\connect signup_base
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA migration AUTHORIZATION wallet_owner;
SQL
    export GOOSE_DRIVER=postgres
    export GOOSE_DBSTRING="host=/tmp sslmode=disable dbname=signup_base user=wallet_migrator role=wallet_owner"
    ./goose -dir db -table migration.goose_db_version up-to 16
    SIGNUP_ISOLATED_PG=1 ./signup.test -test.v -test.timeout=60s -test.run="$1" >results 2>&1 || {
        cat results
        exit 1
    }
    cat results
    grep -q "^=== RUN" results || { echo "No signup tests matched" >&2; exit 1; }
    if grep -q -- "--- SKIP:" results; then exit 1; fi
' sh "${1:-.}"
