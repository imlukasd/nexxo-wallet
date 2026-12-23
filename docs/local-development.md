<!-- nexxo-fp: da531ae6 -->
# Local development

## Run the whole wallet

With Docker Compose and a free port 8080, run `docker compose up --build` and open `http://localhost:8080`. [compose.yaml](../compose.yaml) starts PostgreSQL, creates the roles, applies the migrations once and only then starts the app. If a migration fails, the command fails and the app does not start.

- The passwords in that file are public demo values. The database publishes no port and the app listens only on this computer. Never reuse the file for a deployment.
- `docker compose down` keeps the ledger in the `pgdata` volume. Adding `-v` deletes it permanently.
- Set `WALLET_HTTP_PORT` to use another port. The browser origin follows it.
- `GET /healthz` answers whether the process runs and never asks the database. `GET /readyz` answers whether it may serve: runtime login, privileges, the provisioning and balance triggers and migration version 4 or later. A failure is logged as `database_unavailable` or `schema_incompatible`.
- Roll back by starting the previous image. It accepts a newer migration version, so every migration must stay compatible with the previous image. Never use `goose down` on a database with data: 002 down deletes the ledger.

`scripts/ops001/start.sh`, `migrate.sh`, `ready.sh`, `stop.sh`, `tls.sh`, `breaker.sh`, `hold.sh`, `privileges.sh` and `restore.sh` check this setup on Linux or WSL. Each uses its own disposable project, so they can run in parallel.

## Live settings

`WALLET_MODE=live` refuses to start unless every setting below is safe. The log names the setting at fault, never its value.

| Setting | Requirement |
|---|---|
| WALLET_ORIGIN | Exact browser origin, for example `https://wallet.example.com`: HTTPS, lower case, no path and no `:443` |
| PGHOST, PGDATABASE, PGUSER | Set explicitly, with the `wallet_app` login |
| PGPASSWORD | Its own secret. The published demo password is refused |
| PGSSLMODE | `verify-full`. Point PGSSLROOTCERT at the provider's authority if it is not publicly trusted |
| WALLET_TRUSTED_PROXIES | Comma-separated address ranges of every proxy between the browser and the app, for example `10.20.0.0/16`. Only a literal `/0` is refused, so list the narrowest ranges that contain your proxies and no clients |
| WALLET_HTTP_HOST | `0.0.0.0` in a container, behind an ingress that ends HTTPS |

`scripts/release/bootstrap.sh` and `migrate.sh` read the same PG variables. Set PGSSLMODE=verify-full for them as well: neither script enforces it, and their logins are more powerful than the app's. Bootstrap needs a superuser.

Readiness proves the login, privileges, version, trigger binding and function signatures. It does not compare function bodies, trigger timing or trigger conditions, which only the owner can change.

Run one instance: request limits live in memory.

The ingress must append the address it saw to `X-Forwarded-For`. The app reads that header from the right and stops at the first address outside `WALLET_TRUSTED_PROXIES`. Signup and login answer 503 and log `untrusted_peer` when the connection comes from elsewhere, or `client_address_unknown` when the header gives no usable address. Readiness does not check this, so confirm a release with a real signup.

Two mistakes stay silent. Anyone inside a listed range can claim any address. A proxy that is not listed, such as a CDN in front of the ingress, counts as one client, and all its visitors share one limit. Before release, measure the headers of the chosen host, including a request that sends its own `X-Forwarded-For` lines, and confirm that two different networks get separate limits.

## When writes stop

If a wallet read or transfer finds a missing wallet or opening entry, the process logs `writes stopped` once, answers 503 to every signup and transfer and fails readiness. Reads, receipts, login and logout keep working inside the app. Only faults that a request touches are found, and no request compares a stored balance with the ledger.

A restart alone forgets the stop until the damaged wallet is used again. Restart with `WALLET_WRITES=stopped` instead: signup and transfers stay off across restarts, reads continue and readiness stays green. A green readiness check therefore does not prove that writes are on: confirm a release with a real signup and transfer. The alarm is logged once per process, so during a hold also watch for `integrity_error`. Use the same setting when a fault is found outside the app. Take a snapshot, reconcile it offline and correct the cause, then remove the setting. Never invent a balance: recompute it from the ledger.

Inserting a posted entry also moves the stored balance, but deleting one does not. Putting back a lost opening entry therefore credits the wallet twice. After any repair of `app.decisions`, run this as the owner in the same transaction, with writes stopped:

```sql
UPDATE app.accounts AS a SET balance = (
    SELECT sum(CASE side WHEN 'credit' THEN amount ELSE -amount END)
    FROM app.postings WHERE account_id = a.id
) WHERE a.owner_id IS NOT NULL;
```

## Back up and restore

The bootstrap job holds the superuser login, so it runs both commands. Write the file outside the repository.

```sh
docker compose run --rm -T bootstrap backup.sh >../wallet.dump.new && mv ../wallet.dump.new ../wallet.dump
docker compose run --rm -T bootstrap restore.sh <../wallet.dump
```

Restore only files you trust: a dump runs as the superuser. The rename keeps the last good copy when a backup fails.

Use a shell that passes bytes unchanged, such as sh or bash. PowerShell redirection can corrupt the file. The restore needs an empty database after `bootstrap.sh` and before `migrate.sh`. It refuses a database that already holds a wallet, and applies the whole ledger or nothing. To rehearse without touching your wallet, use another project: take the backup as above, then run `docker compose -p wallet-rehearsal` with `up -d --wait db`, `run --rm bootstrap` and the restore. Set `WALLET_HTTP_PORT` to a free port before starting that app.

It also refuses a damaged ledger, such as one with a missing opening entry or a stored balance that differs from its entries. To investigate one, load the file with `pg_restore` into an isolated database that no app uses.

1. Restore, then start with `WALLET_WRITES=stopped`.
2. Compare the ledger with what users and receipts report. Transfers made after the backup are missing.
3. Remove the setting to accept writes again. Everyone signs in again, because sessions are never backed up.

The file holds password hashes and every transfer. Protect it like the database and delete rehearsal copies.

This is a rehearsal tool, not a production backup plan. Before a live release choose a host that provides point-in-time recovery, encrypted backups with separate access, a schedule and an agreed limit for lost data and downtime.

## Checks

`sh scripts/check.sh go|db|ops|web|browser|api|secrets` runs one group on Linux or WSL. `db` and `browser` need static Goose on PATH, `web` and `browser` need the locked web dependencies and a browser. A database, container or browser suite fails if it reports no pass or any skip. `go` also checks the module boundaries. `api` validates the OpenAPI contract and needs the packages in [requirements.txt](../scripts/api/requirements.txt), locked for Python 3.12 on Linux x64. `secrets` scans every commit with a pinned Gitleaks image and refuses a shallow clone. `go` alone proves nothing about the database, because its database tests skip. CHECK_JOBS sets how many suites run at once, 3 by default.

[CI](../.github/workflows/ci.yml) runs the same seven groups for pull requests and for pushes to main, without secrets or deployment.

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

Go 1.27.3 is the minimum in [go.mod](../go.mod), which also pins the application modules. The image and CI use Go 1.27.4. Use Goose v3.30.2 for SQL migrations (`github.com/pressly/goose/v3/cmd/goose@v3.30.2`). [compose.dev.yaml](../compose.dev.yaml) pins PostgreSQL 18.6 by image digest. Development Compose starts only the database. Check [OpenAPI](../api/openapi.yaml) with openapi-spec-validator 0.9.0 and PyYAML 6.0.3 using local references only.

## Local HTTP checks

Set `WALLET_HTTP_PORT` to the HTTP port in the table. Run `go run ./cmd/wallet` and use the exact origin `http://localhost:<port>`. The process binds only to loopback. At the foundation checkpoint `GET /healthz` returns 200. Readiness and unconnected domain handlers return 503 for admitted requests. Transport checks can reject invalid requests earlier. The foundation route test covers this unwired configuration.

Run `gofmt -l .`, `go build ./...`, `go vet ./...`, `go test ./...` and `go test -race ./...` on a supported Go runner with a C compiler. Check dependency pins before using `go mod tidy`. Some imports first appear in the auth and database tasks.
