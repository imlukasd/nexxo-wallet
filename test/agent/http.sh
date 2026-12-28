#!/bin/sh
# nexxo-fp: 955cde7d
# Run from the repository root on Linux or WSL. The real wallet and its database
# talk over the loopback of a container that has no other network.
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
trap 'rm -f "$tmp/http.test" "$tmp/goose" "$tmp/wallet"; rmdir "$tmp"' EXIT
cp "$goose" "$tmp/goose"
CGO_ENABLED=0 go test -mod=readonly -c -o "$tmp/http.test" ./test/agent/http
CGO_ENABLED=0 go build -mod=readonly -o "$tmp/wallet" ./cmd/wallet
tar -cf - db -C "$tmp" http.test goose wallet |
docker run --rm -i --network none --user postgres --entrypoint sh "$image" -ec '
    cd "$(mktemp -d)"
    tar -xf -
    initdb -D data -A trust -E UTF8 --no-locale >/dev/null
    # The assistant login needs its password, as it does outside this test.
    printf "%s\n" "local all all trust" "host all wallet_app 127.0.0.1/32 trust" \
        "host all wallet_agent 127.0.0.1/32 scram-sha-256" >data/pg_hba.conf
    pg_ctl -D data -l server.log -o "-k /tmp -h 127.0.0.1 -c cluster_name=wallet_agent_http" -w start >/dev/null
    export PGHOST=/tmp
    psql -X -v ON_ERROR_STOP=1 -q <<SQL
CREATE ROLE wallet_owner NOLOGIN;
CREATE ROLE wallet_migrator LOGIN NOINHERIT;
GRANT wallet_owner TO wallet_migrator WITH INHERIT FALSE, SET TRUE;
CREATE ROLE wallet_app LOGIN;
CREATE ROLE wallet_agent LOGIN PASSWORD \$\$agent fixture password\$\$;
CREATE DATABASE agent_base;
GRANT CREATE ON DATABASE agent_base TO wallet_owner;
\connect agent_base
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA migration AUTHORIZATION wallet_owner;
SQL
    export GOOSE_DRIVER=postgres
    export GOOSE_DBSTRING="host=/tmp sslmode=disable dbname=agent_base user=wallet_migrator role=wallet_owner"
    ./goose -dir db -table migration.goose_db_version up-to 15
    # The application checks the migration version before serving traffic.
    psql -Xq -d agent_base -v ON_ERROR_STOP=1 -c "GRANT USAGE ON SCHEMA migration TO wallet_app" \
        -c "GRANT SELECT ON migration.goose_db_version TO wallet_app"
    mkdir -p web/dist
    touch web/dist/index.html
    AGENT_HTTP_DISPOSABLE_PG=1 ./http.test -test.v -test.timeout=110s -test.run="$1" >results 2>&1 || {
        cat results
        exit 1
    }
    cat results
    grep -q "^=== RUN" results || { echo "No agent HTTP tests matched" >&2; exit 1; }
    if grep -q -- "--- SKIP:" results; then exit 1; fi
' sh "${1:-.}"
