<!-- nexxo-fp: da531ae6 -->
# Local development

## Run the whole wallet

With Docker Compose and a free port 8080, run `docker compose up --build` and open `http://localhost:8080`. [compose.yaml](../compose.yaml) starts PostgreSQL, creates the roles, applies the migrations once and only then starts the app. If a migration fails, the command fails and the app does not start.

- The passwords in that file are public demo values. The database publishes no port and the app listens only on this computer. Never reuse the file for a deployment.
- `docker compose down` keeps the ledger in the `pgdata` volume. Adding `-v` deletes it permanently.
- Set `WALLET_HTTP_PORT` to use another port. The browser origin follows it.
- `GET /healthz` answers whether the process runs and never asks the database. `GET /readyz` answers whether it may serve: runtime login, privileges, provisioning trigger and migration version 3 or later. A failure is logged as `database_unavailable` or `schema_incompatible`.
- Roll back by starting the previous image. It accepts a newer migration version, so every migration must stay compatible with the previous image. Never use `goose down` on a database with data: 002 down deletes the ledger.

`scripts/ops001/start.sh`, `migrate.sh`, `ready.sh`, `stop.sh`, `tls.sh`, `breaker.sh`, `hold.sh` and `privileges.sh` check this setup on Linux or WSL. Each uses its own disposable project, so they can run in parallel.

## Live settings

`WALLET_MODE=live` refuses to start unless every setting below is safe. The log names the setting at fault, never its value.

| Setting | Requirement |
|---|---|
| WALLET_ORIGIN | Exact browser origin, for example `https://wallet.example.com`: HTTPS, lower case, no path and no `:443` |
| PGHOST, PGDATABASE, PGUSER | Set explicitly, with the `wallet_app` login |
| PGPASSWORD | Its own secret. The published demo password is refused |
| PGSSLMODE | `verify-full`. Point PGSSLROOTCERT at the provider's authority if it is not publicly trusted |
| WALLET_HTTP_HOST | `0.0.0.0` in a container, behind an ingress that ends HTTPS |

`scripts/release/bootstrap.sh` and `migrate.sh` read the same PG variables. Set PGSSLMODE=verify-full for them as well: neither script enforces it, and their logins are more powerful than the app's. Bootstrap needs a superuser.

Readiness proves the login, privileges, version, trigger binding and function signatures. It does not compare function bodies, trigger timing or trigger conditions, which only the owner can change.

Run one instance: request limits live in memory. Client addresses behind an ingress are not resolved yet, so all visitors would share one signup and sign-in budget. Settle that for the chosen host before deploying.

## When writes stop

If a wallet read or transfer finds a missing opening entry or a negative balance, the process logs `writes stopped` once, answers 503 to every signup and transfer and fails readiness. Reads, receipts, login and logout keep working inside the app. Only faults that a request touches are found.

A restart alone forgets the stop until the damaged wallet is used again. Restart with `WALLET_WRITES=stopped` instead: signup and transfers stay off across restarts, reads continue and readiness stays green. A green readiness check therefore does not prove that writes are on: confirm a release with a real signup and transfer. The alarm is logged once per process, so during a hold also watch for `integrity_error`. Use the same setting when a fault is found outside the app. Take a snapshot, reconcile it offline and correct the cause, then remove the setting. Never edit balances directly.

## Worktrees

Start each lane from the reviewed foundation commit recorded in the SETUP-003 verification log. Check `git status --short --branch` and `git rev-parse HEAD` in each worktree before starting. A worktree isolates checked-out files and the staging area. Git refs, the Docker daemon, host ports and browser cookie scope are still shared.

| Worktree | Branch | Compose project and database | DB port | HTTP port | Browser profile |
|---|---|---|---:|---:|---|
| nexxo-wallet-submission | main | wallet_main | 55430 | 8080 | wallet-main |
| wallet-backend | lane/auth | wallet_auth | 55431 | 8081 | wallet-auth |
| wallet-frontend | lane/web | wallet_web | 55432 | 8082 | wallet-web |

## Disposable PostgreSQL

Use the row for your current worktree. Set `WALLET_DB_PASSWORD` in the process environment to a fresh random value per lane. Keep it outside Git and logs. Reuse that value for the lifetime of its volume. The Compose secret supplies the initialization password to PostgreSQL. The initialization account is for database setup only. [bootstrap.sh](../scripts/release/bootstrap.sh) creates the restricted application roles.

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
