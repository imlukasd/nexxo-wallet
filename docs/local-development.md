<!-- nexxo-fp: da531ae6 -->
# Local worktrees

Start each lane from the reviewed foundation commit recorded in the SETUP-003 verification log. Check `git status --short --branch` and `git rev-parse HEAD` in each worktree before starting. A worktree isolates checked-out files and the staging area. Git refs, the Docker daemon, host ports and browser cookie scope are still shared.

| Worktree | Branch | Compose project and database | DB port | HTTP port | Browser profile |
|---|---|---|---:|---:|---|
| nexxo-wallet-submission | main | wallet_main | 55430 | 8080 | wallet-main |
| wallet-backend | lane/auth | wallet_auth | 55431 | 8081 | wallet-auth |
| wallet-frontend | lane/web | wallet_web | 55432 | 8082 | wallet-web |

## Disposable PostgreSQL

Use the row for your current worktree. Set `WALLET_DB_PASSWORD` in the process environment to a fresh random value per lane. Keep it outside Git and logs. Reuse that value for the lifetime of its volume. The Compose secret supplies the initialization password to PostgreSQL. The initialization account is for database setup only. Phase 1 creates the restricted application roles.

For example, from the backend worktree in PowerShell with the secret already set, run

```powershell
$env:WALLET_DB_PORT = '55431'
docker compose -p wallet_auth -f compose.dev.yaml up -d --wait
docker compose -p wallet_auth -f compose.dev.yaml exec -T db psql -U postgres -d wallet_auth -Atc 'select current_database()'
docker compose -p wallet_auth -f compose.dev.yaml down
```

Compose scopes the network and the pgdata volume by project. Stopping with `down` retains the data. Only discard a volume after verifying that the project is disposable. Use a fresh project name for independent test runs. Keep the port unique and the database name equal to that project name.

Use separate browser profiles even when ports differ. Browsers send cookies for localhost across ports. HTTP tests need one cookie jar per lane and per actor. Keep jars outside the repository.

## Tool versions

Go 1.27.3 and application modules are pinned in [go.mod](../go.mod). Use Goose v3.30.2 for SQL migrations (`github.com/pressly/goose/v3/cmd/goose@v3.30.2`). [compose.dev.yaml](../compose.dev.yaml) pins PostgreSQL 18.6 by image digest. Development Compose starts only the database. Check [OpenAPI](../api/openapi.yaml) with openapi-spec-validator 0.9.0 and PyYAML 6.0.3 using local references only.

## Local HTTP checks

Set `WALLET_HTTP_PORT` to the HTTP port in the table. Run `go run ./cmd/wallet` and use the exact origin `http://localhost:<port>`. The process binds only to loopback. At the foundation checkpoint `GET /healthz` returns 200. Readiness and unconnected domain handlers return 503 for admitted requests. Transport checks can reject invalid requests earlier. The foundation route test covers this unwired configuration.

Run `gofmt -l .`, `go build ./...`, `go vet ./...`, `go test ./...` and `go test -race ./...` on a supported Go runner with a C compiler. Check dependency pins before using `go mod tidy`. Some imports first appear in the auth and database tasks.
