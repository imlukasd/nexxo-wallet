#!/bin/sh
# nexxo-fp: 7687c4d7
# Run from the repository root on Linux or WSL. No published ports or volumes.
set -eu
image=$(awk '/image: postgres:/ {print $2; exit}' compose.dev.yaml)
case "$image" in postgres:*@sha256:*) ;; *) exit 1 ;; esac
goose=$(command -v goose)
go version -m "$goose" | awk '
    $1=="mod" && $2=="github.com/pressly/goose/v3" && $3=="v3.30.2" { version=1 }
    $2=="CGO_ENABLED=0" { static=1 }
    END { exit !(version && static) }
'
tmp=$(mktemp -d)
trap 'rm -f "$tmp/eval.test" "$tmp/goose"; rmdir "$tmp"' EXIT
cp "$goose" "$tmp/goose"
CGO_ENABLED=0 go test -mod=readonly -c -o "$tmp/eval.test" ./test/evals
tar -cf - db -C "$tmp" eval.test goose |
docker run --rm -i --network none --user postgres --entrypoint sh "$image" -ec '
    cd "$(mktemp -d)"
    tar -xf -
    initdb -D data -A trust -E UTF8 --no-locale >/dev/null
    pg_ctl -D data -l server.log -o "-k /tmp -h \"\" -c cluster_name=wallet_eval" -w start >/dev/null
    psql -Xq -h /tmp -v ON_ERROR_STOP=1 <<SQL
CREATE ROLE wallet_owner NOLOGIN;
CREATE ROLE wallet_migrator LOGIN NOINHERIT;
GRANT wallet_owner TO wallet_migrator WITH INHERIT FALSE, SET TRUE;
CREATE ROLE wallet_app LOGIN;
CREATE ROLE wallet_agent LOGIN;
CREATE DATABASE eval_base;
GRANT CREATE ON DATABASE eval_base TO wallet_owner;
\connect eval_base
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA migration AUTHORIZATION wallet_owner;
SQL
    export GOOSE_DRIVER=postgres
    export GOOSE_DBSTRING="host=/tmp sslmode=disable dbname=eval_base user=wallet_migrator role=wallet_owner"
    ./goose -dir db -table migration.goose_db_version up-to 15
    result=0
    EVAL_DISPOSABLE_PG=1 ./eval.test -test.v -test.timeout=120s >results 2>&1 || result=$?
    cat results
    if grep -q -- "--- SKIP:" results; then exit 1; fi
    for name in TestIndependentIntent TestCommitRecovery TestBlockedCancellation TestAdmission TestByteLimits TestCompleteHistory TestIdentityIsolation; do
        grep -q "^--- PASS: $name " results || exit 1
    done
    exit "$result"
'
