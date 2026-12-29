<!-- nexxo-fp: da531ae6 -->
# Local development

## Run the whole wallet

With Docker Compose and a free port 8080, run `docker compose up --build` and open `http://localhost:8080`. [compose.yaml](../compose.yaml) starts PostgreSQL, creates the roles, applies the migrations once and only then starts the app. If a migration fails, the command fails and the app does not start.

- The passwords in that file are public demo values. The database publishes no port and the app listens only on this computer. Never reuse the file for a deployment.
- `docker compose down` keeps the ledger in the `pgdata` volume. Adding `-v` deletes it permanently.
- Set `WALLET_HTTP_PORT` to use another port. The browser origin follows it.
- `GET /healthz` answers whether the process runs and never asks the database. `GET /readyz` answers whether it may serve: runtime login, privileges, the provisioning and balance triggers and migration version 13 or later. A failure is logged as `database_unavailable` or `schema_incompatible`. It also answers 503 with `writes_stopped` [while writes are stopped](#when-writes-stop).
- Roll back by starting the previous image. It accepts a newer migration version, so every migration must stay compatible with the previous image. After 010, an image from before the PIN answers 503 to new transfers of users who have one. Never use `goose down` on a database with data: 002 down deletes the ledger.

`scripts/ops001/agent.sh`, `start.sh`, `migrate.sh`, `ready.sh`, `stop.sh`, `tls.sh`, `breaker.sh`, `busy.sh`, `hold.sh`, `privileges.sh`, `reconcile.sh`, `restore.sh` and `resume.sh` check this setup on Linux or WSL. Each uses its own disposable project, so they can run in parallel.

## Live settings

`WALLET_MODE=live` refuses to start unless every setting below is safe. The log names the setting at fault, never its value.

| Setting | Requirement |
|---|---|
| WALLET_ORIGIN | Exact browser origin, for example `https://wallet.example.com`: HTTPS, lower case, no path and no `:443` |
| PGHOST, PGDATABASE, PGUSER | Set explicitly, with the `wallet_app` login |
| PGPASSWORD | Its own secret. The published demo password is refused |
| PGSSLMODE | `verify-full`. Point PGSSLROOTCERT at the provider's authority if it is not publicly trusted |
| WALLET_TRUSTED_PROXIES | Comma-separated address ranges of every proxy between the browser and the app, for example `10.20.0.0/16`. Only a literal `/0` is refused, so list the narrowest ranges that contain your proxies and no clients |
| WALLET_CLIENT_HEADER | Leave it unset to read `X-Forwarded-For`. Set `X-Real-IP` only for a host that overwrites that header with the client it saw. Any other value is refused |
| WALLET_HTTP_HOST | `0.0.0.0` in a container, behind an ingress that ends HTTPS |
| WALLET_AGENT_PASSWORD | Optional. Its own secret for the `wallet_agent` login. The published demo password is refused. Without it there is no `/mcp`, nothing to sign in to, and the wallet works as before |

`scripts/release/bootstrap.sh` and `migrate.sh` read the same PG variables. Set PGSSLMODE=verify-full for them as well: neither script enforces it, and their logins are more powerful than the app's. Bootstrap needs a superuser.

Readiness proves the login, privileges, version, trigger binding and function signatures. It does not compare function bodies, trigger timing or trigger conditions, which only the owner can change.

Run one instance: request limits live in memory.

By default the ingress must append the address it saw to `X-Forwarded-For`. The app reads that header from the right and stops at the first address outside `WALLET_TRUSTED_PROXIES`. Signup, login and password change answer 503 and log `untrusted_peer` when the connection comes from elsewhere, or `client_address_unknown` when the header gives no usable address. Readiness does not check this, so confirm a release with a real signup.

With `WALLET_CLIENT_HEADER=X-Real-IP` the app reads only that header, still only from a peer in `WALLET_TRUSTED_PROXIES`. A missing, repeated or malformed value, or an address inside those ranges, answers 503 in the same way and never falls back to `X-Forwarded-For`.

Railway needs this mode, with `WALLET_TRUSTED_PROXIES=100.64.0.0/10`. Measured on 2026-12-24 from two networks: it replaced forged `X-Real-IP` and `X-Forwarded-For` values and set `X-Real-IP` to the caller. Other headers, such as `CF-Connecting-IP`, passed through, and the app reads none of them. It also added a hop to `X-Forwarded-For` whose range differed between its Singapore and Hong Kong edges. Railway documents the header, not the peer range. No caller used IPv6. If the range changes, signup, login and password change answer 503 with `untrusted_peer`. Another service in the same Railway project could reach the app directly and claim any address, so run nothing untrusted there.

Four mistakes stay silent, and a normal signup works with all of them:

- Anyone inside a listed range can claim any address.
- A proxy that is not listed, such as a CDN in front of the ingress, counts as one client, and all its visitors share one limit.
- Leaving out `WALLET_CLIENT_HEADER` on a host like Railway has the same effect, because its extra hop counts as the client.
- Selecting `X-Real-IP` on a host that passes on the client's own value gives a client a new limit with every forged value.

Before release, measure the headers of the chosen host, including requests that send their own `X-Forwarded-For` and `X-Real-IP`. On the released app, confirm that two networks get separate limits and that a forged header does not reset one.

## Deploy on Railway

Three services in one project, created in this order. All build from this repository, pinned to one commit.

| Service | Dockerfile | Start command | Needs |
|---|---|---|---|
| `db` | `deploy/railway/db.Dockerfile` | Default | A volume at `/var/lib/postgresql`, POSTGRES_DB=wallet and POSTGRES_PASSWORD. No public domain |
| `jobs` | `deploy/railway/db.Dockerfile` | `sh jobs.sh` | PGHOST, PGDATABASE, WALLET_DB_CA, WALLET_SUPERUSER_PASSWORD (the one of `db`), WALLET_MIGRATOR_PASSWORD, WALLET_APP_PASSWORD and, for assistants, WALLET_AGENT_PASSWORD. Restart policy: never |
| `wallet` | `Dockerfile` | See below | The [live settings](#live-settings), PORT and WALLET_HTTP_PORT with the same value, WALLET_DB_CA, PGSSLROOTCERT=/tmp/db-ca.crt. Health check on `/readyz`, one replica |

```sh
/bin/sh -c 'printf "%s\n" "$WALLET_DB_CA" >/tmp/db-ca.crt && exec /app/wallet'
```

- `db` creates its key and certificate on the volume at the first start and prints the certificate. That text is public and becomes WALLET_DB_CA. It is valid for one year. PGHOST is the private domain of `db`, because the certificate names it.
- `jobs` creates the roles, migrates, checks the ledger and exits. Run it again for a new migration or a ledger check.
- Use a different random password for each login. Never reuse the ones in compose.yaml.
- The free plan has no scheduled jobs, so the ledger check runs by hand. There are no automatic backups.

## Connect an AI assistant

The wallet shows its own address under "Connect an AI assistant" in the account. It follows the server, so always copy it from the wallet that you want to connect:

| Wallet | Address |
|---|---|
| Live | `https://nexxo-wallet-production.up.railway.app/mcp` |
| Local | `http://localhost:8080/mcp` |

In live mode the address is WALLET_ORIGIN plus `/mcp`. It exists only if WALLET_AGENT_PASSWORD is set. The examples below use the live wallet. Claude Code can sign in. Add the address, then run `/mcp` inside Claude Code and choose to authenticate. The wallet opens in the browser and asks for the password and what the assistant may do:

```sh
claude mcp add --transport http nexxo-wallet https://nexxo-wallet-production.up.railway.app/mcp
```

Another assistant needs a token. Open "Connect an AI assistant" in the account of the wallet, enter a name and the password, and copy the address and the token. The same works for Claude Code:

```sh
claude mcp add --transport http nexxo-wallet https://nexxo-wallet-production.up.railway.app/mcp --header "Authorization: Bearer <token>"
```

Then ask, for example, "How much did I send to bao this month?" or "Send 100k to bao". The second one answers with a link to the wallet, where the transfer waits for the PIN. Claude on the web calls from Anthropic's network, so it needs a deployed wallet with a public HTTPS address. That route is untested. The app and the database carry their own time zone data, so update both images together.

- The assistant login is checked on every connection. If it can do more than it should, `/mcp` answers 503 and logs `agent_role_unsafe`. The wallet and its readiness are not affected.
- To switch assistants off, unset WALLET_AGENT_PASSWORD for the app and for bootstrap, run bootstrap again and restart the app. Bootstrap then removes the password of the login.
- A host that supports MCP Apps shows a prepared transfer as a card. The card was tested in a page that plays the host, not in Claude. Without it, the text of the answer says the same.
- A restored backup starts without any connection. Users create new ones. Restore with this image or a newer one. An older one would bring ended tokens back.
- The design is in [mcp.md](mcp.md).

## When writes stop

If a wallet read, transfer or recipient check finds a missing wallet or opening entry, the process logs `writes stopped` once, answers 503 to every signup and transfer and fails readiness. Reads, receipts, login and logout keep working inside the app. It also saves the stop in `app.write_stops`, so the database refuses writes from every process and after a restart. If the log says `write stop not saved`, only that process refuses writes for now. It tries again on refused requests, at most every 5 seconds. Until `write stop saved` appears, restart only with `WALLET_WRITES=stopped`.

A request finds only the faults it touches and never compares a stored balance with the ledger. The ledger check does, for every wallet. Run it before opening writes and then on a schedule, such as hourly:

```sh
docker compose run --rm -T --no-deps migrate reconcile.sh
```

| Exit | Meaning | What to do |
|---|---|---|
| 0 | Every wallet agrees with its entries | Nothing |
| 1 | Damage found, writes are stopped | Follow the steps below |
| 2 | The check could not finish. It proves nothing and stops nothing | Fix the cause and run it again |
| 3 | Damage found, but the stop could not be saved. Writes may still be on | Restart with `WALLET_WRITES=stopped` at once |

Alert on every exit except 0, and also when no 0 arrived for two hours: a scheduler that died reports nothing. On a local machine 2 million entries took about 7 seconds. The check gives up after 5 seconds of waiting for a lock or 5 minutes in one statement.

The output counts faults and names nobody: `ownership` (user without wallet or the reverse), `opening` (not exactly one valid opening credit), `balance` (stored balance differs from the entries), `recipient` (credited wallet is not the named one), `overdraft` (a balance below zero at any point) and `shards` (a shard of a busy wallet that has no row, so a payment to it would fail. Mark the wallet again to create it). `batch` counts batches whose lines differ from their payments or whose refusal has no reason. A batch that was deleted together with its lines leaves no trace here, because a payment does not name its batch, and its key could then pay again. Only the owner can delete one. It takes no wallet lock, so transfers continue. It reads the tables, not the views that serve receipts and history, and it cannot see a payment that was rewritten consistently, such as a changed amount with matching balances: that needs a record kept outside this database.

To reopen writes:

1. Restart with `WALLET_WRITES=stopped`. Reads continue and readiness is green again, so users can still see their money. A green readiness check therefore does not prove that writes are on.
2. Take a backup, find the cause and repair it as the owner. Never invent a balance: recompute it from the ledger.
3. Run `docker compose run --rm -T --no-deps migrate resume.sh`. It repeats the check and reopens writes only if the ledger is clean. The app login cannot do this.
4. Restart without the setting, because a process that found the fault also remembers it. Confirm with a real signup and transfer.

The alarm is logged once per process, so during a hold also watch for `integrity_error`.

Put a lost entry back with its original `id`, `seq` and time from a backup, using `OVERRIDING SYSTEM VALUE`. A new `seq` would place it after the payments it funded, and the check would report an overdraft.

Inserting a posted entry also moves the stored balance, but deleting one does not. Putting back a lost opening entry therefore credits the wallet twice. After any repair of `app.decisions`, run this as the owner in the same transaction, with writes stopped. It puts all money of a [busy wallet](extensions.md#money-007--busy-wallet-with-sharded-credits) back into its row, because the ledger total already includes what its shards hold:

```sql
UPDATE app.balance_shards SET balance = 0;
UPDATE app.accounts AS a SET balance = (
    SELECT sum(CASE side WHEN 'credit' THEN amount ELSE -amount END)
    FROM app.postings WHERE account_id = a.id
) WHERE a.owner_id IS NOT NULL;
```

## Mark a busy wallet

Everyone who pays the same wallet waits for its row. For a wallet that many people pay at once, split its incoming credits into 64 parts:

```sh
docker compose run --rm -T --no-deps migrate mark-busy.sh <handle> 64
```

The balance, receipts and history look the same. `0` sends new credits to the row again, and money that is already in a part stays spendable. From then on never run the jobs of an image from before migration 011: its ledger check misses the parts and stops all writes, and its restore refuses a good backup. The older app image can still run, but its page can show a wrong "balance after" on older entries of a busy wallet.

To make an older `jobs` image safe again, mark the wallet with `0`, then run the repair [above](#when-writes-stop) with writes stopped. It moves all money back into the row.

## Back up and restore

The bootstrap job holds the superuser login, so it runs both commands. Write the file outside the repository.

```sh
docker compose run --rm -T bootstrap backup.sh >../wallet.dump.new && mv ../wallet.dump.new ../wallet.dump
docker compose run --rm -T bootstrap restore.sh <../wallet.dump
```

Restore only files you trust: a dump runs as the superuser. The rename keeps the last good copy when a backup fails.

Use a shell that passes bytes unchanged, such as sh or bash. PowerShell redirection can corrupt the file. The restore needs an empty database after `bootstrap.sh` and before `migrate.sh`. It refuses a database that already holds a wallet, and applies the whole ledger or nothing. To rehearse without touching your wallet, use another project: take the backup as above, then run `docker compose -p wallet-rehearsal` with `up -d --wait db`, `run --rm bootstrap` and the restore. Set `WALLET_HTTP_PORT` to a free port before starting that app.

It also runs the ledger check and refuses a damaged ledger. A stop that was open during the backup is still open after the restore. To investigate one, load the file with `pg_restore` into an isolated database that no app uses.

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
