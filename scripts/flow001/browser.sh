#!/bin/sh
# nexxo-fp: 06ef7cfb
# Run from the repo root on Linux or WSL with static Goose and locked web dependencies.
set -eu
image=$(awk '/image: postgres:/ {print $2; exit}' compose.dev.yaml)
case "$image" in postgres:*@sha256:*) ;; *) exit 1 ;; esac
goose=$(command -v goose)
go version -m "$goose" | awk '
    $1=="mod" && $2=="github.com/pressly/goose/v3" && $3=="v3.30.2" { version=1 }
    $2=="CGO_ENABLED=0" { static=1 }
    END { exit !(version && static) }
' || { echo "Expected static Goose v3.30.2" >&2; exit 1; }

pid=
db=
tmp=$(mktemp -d)
cleanup() {
    if [ -n "${pid:-}" ]; then
        kill "$pid" 2>/dev/null || :
        wait "$pid" 2>/dev/null || :
    fi
    if [ -n "${db:-}" ]; then docker rm -f "$db" >/dev/null; fi
    rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 1' INT TERM
go build -mod=readonly -o "$tmp/wallet" ./cmd/wallet
cp "$goose" "$tmp/goose"
mkdir "$tmp/web"
node=node
dist=$tmp/web/dist
if ! command -v node >/dev/null && command -v node.exe >/dev/null; then
    node=node.exe
    dist="$(wslpath -w "$tmp/web")/dist"
fi
(cd web && "$node" node_modules/vite/bin/vite.js build --outDir "$dist")

# Publish only a random loopback port. TCP admits just the two disposable logins of the wallet.
db=$(docker run -d --rm -p 127.0.0.1::5432 --user postgres --entrypoint sleep "$image" 420)
port=$(docker port "$db" 5432/tcp | cut -d: -f2)
password=$(openssl rand -hex 32)
tar -cf - db -C "$tmp" goose | docker exec -i "$db" sh -ec '
    cd /tmp
    tar -xf -
    initdb -D data -A trust -E UTF8 --no-locale >/dev/null
    printf "%s\n" "local all all trust" "host flow wallet_app,wallet_agent 0.0.0.0/0 scram-sha-256" >data/pg_hba.conf
    pg_ctl -D data -l server.log -o "-k /tmp -h 0.0.0.0" -w start >/dev/null
'
docker exec -i "$db" psql -Xq -h /tmp -v ON_ERROR_STOP=1 <<SQL
CREATE ROLE wallet_owner NOLOGIN;
CREATE ROLE wallet_migrator LOGIN NOINHERIT;
GRANT wallet_owner TO wallet_migrator WITH INHERIT FALSE, SET TRUE;
CREATE ROLE wallet_app LOGIN PASSWORD '$password';
CREATE ROLE wallet_agent LOGIN PASSWORD '$password';
CREATE DATABASE flow;
GRANT CREATE ON DATABASE flow TO wallet_owner;
\connect flow
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA migration AUTHORIZATION wallet_owner;
SQL
docker exec "$db" sh -ec '
    cd /tmp
    export GOOSE_DRIVER=postgres
    export GOOSE_DBSTRING="host=/tmp sslmode=disable dbname=flow user=wallet_migrator role=wallet_owner"
    ./goose -dir db -table migration.goose_db_version up-to 16
    # The application checks the migration version before serving traffic.
    psql -Xq -h /tmp -U postgres -d flow -v ON_ERROR_STOP=1 -c "GRANT USAGE ON SCHEMA migration TO wallet_app" \
        -c "GRANT SELECT ON migration.goose_db_version TO wallet_app"
'
# Confirm TCP access with the restricted login before testing the executable.
PGPASSWORD="$password" docker exec -e PGPASSWORD "$db" \
    psql -Xq -h 127.0.0.1 -U wallet_app -d flow -v ON_ERROR_STOP=1 \
    -c 'SELECT id FROM app.journal LIMIT 0' >/dev/null

http=${WALLET_HTTP_PORT:-8080}
case "$http" in *[!0-9]*|0*) echo "Invalid local port" >&2; exit 1 ;; esac
origin=http://localhost:$http
if curl --noproxy '*' --max-time 3 -s -o /dev/null "$origin/healthz"; then
    echo "Test HTTP port already in use" >&2
    exit 1
fi
(
    cd "$tmp"
    # Pass the password via stdin to a clean environment. Do not inherit live DB settings.
    exec env -i PATH="$PATH" WALLET_HTTP_PORT="$http" PGHOST=127.0.0.1 PGPORT="$port" \
        PGDATABASE=flow PGUSER=wallet_app PGSSLMODE=disable sh -ec '
            read -r PGPASSWORD
            export PGPASSWORD WALLET_AGENT_PASSWORD="$PGPASSWORD"
            exec ./wallet
        ' <<EOF
$password
EOF
) >"$tmp/server.log" 2>&1 &
pid=$!
unset password
i=0
until curl --noproxy '*' --max-time 2 -fs -o /dev/null "$origin/healthz"; do
    i=$((i+1))
    if ! kill -0 "$pid" 2>/dev/null || [ "$i" -gt 100 ]; then
        echo "Local wallet did not start" >&2
        exit 1
    fi
    sleep 0.1
done
"$node" scripts/flow001/payment.mjs "$http" "$db"
"$node" scripts/flow001/batch.mjs "$http" "$db"
"$node" scripts/flow001/prepared.mjs "$http" "$db"
"$node" scripts/flow001/assistant.mjs "$http" "$db"
"$node" scripts/flow001/signin.mjs "$http" "$db"
docker exec "$db" pg_ctl -D /tmp/data -w stop >/dev/null
status=$(curl --noproxy '*' -sS --max-time 10 -o /dev/null -w '%{http_code}' "$origin/readyz")
[ "$status" = 503 ] || { echo "Expected readiness 503 with DB offline, got $status" >&2; exit 1; }
echo "PASS readiness detects unavailable database"
