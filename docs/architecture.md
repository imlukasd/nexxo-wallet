<!-- nexxo-fp: 4e60ad3d -->
# Wallet architecture


## Process and dependency direction

One Go service and one PostgreSQL database. Serve a production React / TypeScript bundle from the same origin as JSON routes. No distributed transaction or background posting worker. Use one app instance for local throttles. Deployment and smoke tests live in the [implementation plan](implementation-plan.md).

- The composition root in `cmd/wallet` wires auth, money and shared HTTP guards. Auth and money depend on `internal/edge` and the pool, never on each other. No domain module imports the composition root.
- The browser sends an immutable intent. The edge validates transport and session. The money handler parses the command, calls the DB function in one transaction, commits and only then writes the receipt. Refresh reads the journal. A failed refresh never changes the decision.
- Signup is the other money path. Password hashing happens before opening the transaction. The user insert provisions exactly one credit through the trigger. A failed session insert must roll back both user and credit.

## Shared Go signatures

The compiled [identity and guard types](../internal/edge/guard.go), [HTTP middleware and responses](../internal/edge/http.go) and [JSON decoder](../internal/edge/json.go) define the shared Go API. Use one guard per service instance. See [local development](local-development.md) for worktree settings.

The domain packages will supply these entry points when their tasks land.

```go
// auth.New(pool *pgxpool.Pool, live bool) *Service
// (*auth.Service).Register(mux *http.ServeMux)
// (*auth.Service).Resolve(r *http.Request) (edge.User, error)
// money.Register(mux *http.ServeMux, pool *pgxpool.Pool, guard edge.Guard)
```

Resolve returns edge.ErrUnauthorized for absent or invalid sessions and a distinct internal error for database failure. Authorize runs Resolve and checks X-Actor-ID on every route that needs a user, except /v1/me and logout. NewGuard adds the actor send limit on POST transfers. The recipient check has a limit of its own. The amount handler receives only the resolved user as authority. Global middleware owns request ID, size, origin, required header, JSON media type on POSTs, headers and safe logs. StrictJSON writes the failure once and returns false. Auth owns auth throttling. Integrator wires all routes, including /healthz (liveness) and /readyz (check DB and schema without user data). The Go router uses method-qualified patterns. Do not serve the SPA as a 200 response for /v1 errors.

## Decisions and revisit conditions


| Choice | Reason | Revisit when |
|---|---|---|
| Go net/http, pgx v5, PostgreSQL, Goose SQL migrations | One owner for transaction boundaries, easy to inspect locking. Matches the candidate's background | Use sqlc selectively for typed reads when worthwhile. Review generated headers and transaction binding |
| React + TypeScript + Vite built into one same-origin image | One origin for cookies and CSRF. Serve static files from a read-only directory inside the final image. Files with a content hash in their name may be cached for a year. Everything else stays no-store | Split the frontend if distribution and release requirements diverge |
| Store each wallet's balance beside the journal, moved by a trigger on every posted entry | The journal stays the authority. Summing it on every send took about 0.4 to 0.6 s for a wallet with a million entries, while its lock held up everyone paying that wallet. The cost is a second value that could drift | See the next row |
| Split the balance of a wallet that the owner marked as busy into shards | Money in cannot overdraw, so payers on different shards need not wait for each other. The shard is random, so two payers can still meet. Money out still takes the wallet's row lock. The cost is that a payment out may have to empty the shards, which briefly holds up all payers | Shards are not enough. Then post credits later in batches |
| Single-currency paired entries | Exactly two legs per movement. One constraint surface, no pending batch to seal | Fees, splits or FX require a different journal with closed multi-leg entries and currency rules |
| A batch pays every line or none, in one transaction | Nobody outside can refuse a single line, and what usually fails, such as the balance or the PIN, concerns all of them. One key has one answer after a crash, without a worker. The cost: up to 21 wallets stay locked together, so one slow recipient holds up people who pay the others | Money leaves this database, or batches need hundreds of lines. Then reserve the total first and settle line by line |
| Atomic final decisions, no key expiry in this demo | A lost response can be retried even after restart. Denials also stay final | Define retention, tombstones, privacy policy and archival strategy before production |
| Passwords and opaque sessions | No email or provider dependency. Logout revokes future requests server-side. A version per user ends all sessions at once | Add passkeys and verified recovery before higher-risk use |
| The transfer PIN travels in the transfer request, without a separate approval token | Key, recipient, amount and PIN arrive together, so an approval cannot be reused for another payment. A token would add a second request, an expiry and a table without closing a gap here | Approval moves to another device or service, or a second factor is added. Then use a stored intent and a single-use approval bound to recipient and amount |

## A worked example

VND is the only unit. Parse canonical digits to checked int64. Use BIGINT for each amount and PostgreSQL NUMERIC for sums, scan those as decimal strings. No JSON numbers for money. Use BigInt or digit strings on the client. No implicit conversions through float.

| Posted event | Debit | Credit | VND | A balance | B balance | Cash asset |
|---|---|---|---:|---:|---:|---:|
| A joins | Demo cash | A | 1,000,000 | 1,000,000 | — | 1,000,000 |
| B joins | Demo cash | B | 1,000,000 | 1,000,000 | 1,000,000 | 2,000,000 |
| A pays B | A | B | 120,000 | 880,000 | 1,120,000 | 2,000,000 |
| A retries the same intent | — | — | 0 new | 880,000 | 1,120,000 | 2,000,000 |

The wallet is a liability from the platform's perspective. Debit reduces it. Credit increases it. Demo cash is a simulated debit-normal asset. A transfer moves a liability between owners. Matching totals do not establish external backing.

## Storage boundary

Integrator creates schema `app` and 001. Use a separate owner for migrations. Runtime role `wallet_app` has USAGE, no CREATE, no inherited owner role, no DDL. Revoke CREATE from PUBLIC on public schema where applicable. Use a dedicated database. Pin one PostgreSQL major version locally, in CI and on the host. Use a non-login object owner, a separate migration credential authorized to assume that role, and an unrelated runtime credential.

- **001 · integrator** — `app.users(id uuid primary key, handle text unique not null, password_phc text not null)`. ID cannot equal zero UUID. Enforce the Handle pattern from the [OpenAPI contract](../api/openapi.yaml). No rename or deletion. Runtime SELECT and INSERT only. Client never receives password_phc.
- **002 · money** — `app.accounts(id uuid primary key, owner_id uuid unique references app.users)`. CHECK exactly one of (id is all-zero UUID and owner_id IS NULL) or (id is nonzero, owner_id IS NOT NULL and id = owner_id). Insert the single demo cash row in migration. Wallet ID equals user ID.
- **002 · money** — `app.decisions(id uuid primary key, seq bigint generated always as identity (CACHE 1) unique, kind text, debit uuid, credit uuid, amount bigint, k uuid, target text, outcome text, recorded_at timestamptz)`. Both account IDs reference accounts. All columns NOT NULL except credit, k and target. Generate id in DB, use clock_timestamp() for display. No sequence number exposed as a global transaction count. Index (debit,seq DESC) and (credit,seq DESC), narrowed to posted rows by 005. Use a fixed VND unit throughout.
- **003 · auth** — sessions keyed by token digest, with user FK and absolute expiry. Only the auth module uses session access. No session privileges required for money functions.
- **004 · money** — `app.accounts.balance bigint`, never negative for a wallet and NULL for demo cash. Every signup debits cash, so one stored cash balance would make all signups wait for each other. Forward only: the previous image runs on this schema unchanged.
- **005 · money** — Both history indexes hold posted rows only. Building them blocks transfers and signups until 005 commits.
- **006 · money** — `app.write_stops` holds at most one open stop. While it is open, `app.send` and `app.provision_wallet` raise WS001. The runtime may read it and call `app.stop_writes(reason)`, which can only stop. Forward only: the previous image runs on this schema and its writes stop too, but its readiness does not show it.
- **007 · auth** — `users.auth_version`, `sessions.auth_version` and `sessions.last_seen_at`. The view `app.live_sessions` defines a valid session. The runtime still has no UPDATE on users or sessions. It calls `app.touch_session`, `app.end_sessions` and `app.change_password`, and each acts only on the user of a live session. Forward only: the previous image runs on this schema, but it applies neither the idle limit, the version nor the reserved handles. Deleted sessions stay deleted there, but a sign-in that lost the race with a password change could work there until its 12 hours end. It locks users and sessions until it commits, which blocks sign-in as well. Its index covers only sessions.
- **008 · money** — An index on posted sender and recipient pairs answers "paid before" without reading the history. Building it blocks transfers and signups until 008 commits.
- **009 · auth** — `app.transfer_pins` holds the Argon2id hash of each PIN, a version that grows with every change, the tries since the last correct one, 0 to 5, and a number for each try. The runtime may read it. It writes only through `app.set_pin`, which needs a live session and the user version read with the password, `app.reserve_pin_try` and `app.clear_pin_tries`. Forward only: the previous image ignores the table.
- **010 · money** — `app.send` takes a fifth argument, the version of the PIN that was checked. The body lives in `app.decide_send`, which nobody may call directly. The four-argument function stays for the previous image and refuses new transfers of a user who has a PIN, so that image answers 503 for them and moves nothing. Drop it once that image is retired. Forward only.
- **011 · money** — `app.busy_wallets` names the wallets whose credits go to shards, and `app.balance_shards` holds those parts. The runtime has no right on either. Only the owner calls `app.mark_busy`. `app.wallets` returns the row plus all shards. The foreign key to accounts waits for open transfers and holds up new ones until 011 commits. Forward only: the previous app image runs on this schema, also with a busy wallet, but its `jobs` image does not. Its ledger check reads the row alone, so once a wallet is marked it reports a fault and stops all writes.
- **012 · money** — `app.batches` and `app.batch_lines` hold what a payer asked for with one key. `app.send_batch` posts every line as an ordinary decision, or none. The runtime reads them only through `app.batch_receipts`. `app.decide_send` refuses a key that a batch used, and the other way round. It locks accounts first, so it waits for open transfers and signups, holds up new ones until it commits and cannot deadlock with them. Forward only: the previous app image shows the lines as ordinary payments and refuses a key of a batch, but cannot look one up. The ledger check of the previous `jobs` image does not know batches, so never reopen writes with it.

| Decision shape | debit | credit | k / target | outcome | amount |
|---|---|---|---|---|---|
| seed | cash | nonzero wallet | both NULL | posted | exactly 1000000 |
| send | actor wallet | different nonzero wallet | both present | posted or insufficient_funds | 1…1000000 |
| send | actor wallet | NULL | both present | recipient_not_found or self_transfer | 1…1000000 |

Implement a closed CHECK disjunction. Specify every nullable field with explicit IS NULL or IS NOT NULL in each branch. Enforce the whole shape with CHECK ((branch1 OR branch2 OR branch3) IS TRUE). Reject NULL function arguments explicitly. Disallow cash on sends, distinct-wallet violations and out-of-domain outcomes. Resolve a target from its immutable handle, including for insufficient funds. Qualify columns with SQL aliases to avoid collisions with return variables. Restrict target to canonical handles, verify target ↔ credit mapping inside the writer. Partial unique (credit) WHERE kind='seed'. Unique (debit,k) WHERE kind='send'. No deletion job. Authorization failures, malformed syntax and key mismatches create no decision. Only posted decisions are journal entries. Give runtime SELECT on app.journal, app.postings, app.wallets (wallet ID and balance) and app.receipts (send decisions only, expose debit, k, id, target, amount and outcome). Filter by authenticated actor on every wallet, history and receipt query. Restrict runtime access to these read views plus EXECUTE on the transfer function for ledger operations. Deny all direct mutation of decisions, accounts and views, including TRUNCATE and writes through automatically updatable views.

**Provisioning** — A row-level AFTER INSERT trigger on users creates the corresponding account and seed decision in the same transaction. The signup handler also creates a session in that transaction. Send Set-Cookie only after confirmed commit. On duplicate handle roll back. If signup response is lost, offer sign-in with that handle. Never reissue a seed on login. Run all migrations before accepting traffic.

**Views** — `app.journal` projects posted rows only. `app.postings` expands each journal row via UNION ALL into (entry_id, account_id, side, amount), both amounts positive. Use only lowercase credit and debit sides. Verify wallet identity, ownership and exactly one valid opening seed before calculating funds. A missing account or missing seed for a user is an integrity fault. Stop the operation, flag the fault and never synthesize zero. Wallet reads and the sender check after locking use the stored balance. It must always equal this formula, where $1 is the wallet ID. The migration, the restore check and the tests recompute it from the ledger.

```sql
SELECT COALESCE(SUM(amount) FILTER (WHERE side = 'credit'), 0)
     - COALESCE(SUM(amount) FILTER (WHERE side = 'debit'), 0) AS balance_vnd
FROM app.postings
WHERE account_id = $1;
```

The opening credit has no debit. Default each aggregate separately. Cash uses the reverse sign. Validate independently from raw decisions. History selects journal rows directly with either matching account.

**Balances** — The trigger `app.apply_posting` runs after each posted insert, in the same transaction, and requires every wallet of the entry to exist. app.send already holds every row that it changes, so it adds no lock and no new order. The one exception is a wallet that is marked or unmarked during the transfer: the trigger may then credit another row than the one locked. The money stays exact, and a deadlock is retried and logged. It does not follow an UPDATE or DELETE of a decision, which only the owner can do and nothing in the application does. Requests do not compare balance and journal, so drift is found only by reconciliation.

**Reconciliation** — `scripts/release/reconcile.sql` compares every wallet with raw decisions in one statement, so it sees one snapshot and running transfers cause no false alarm. A matching system total proves little: two errors of opposite sign cancel out. It adds the shards to the row of each wallet. It checks each wallet, the named recipient, the lowest running balance, and that every batch was paid as written or not at all. `reconcile.sh`, `resume.sh` and `restore.sh` share it.

**Write stop** — The breaker stops its own process first, then saves the stop in a separate transaction, because the rollback of the failed one would undo it. `app.send` looks for a stop in a fresh command after its lock wait, so a queued transfer sees a stop that committed meanwhile. A write past that point can still commit. Reopening runs the check and clears the stop in one repeatable-read transaction. A fault reported meanwhile changes the same row, so clearing fails.

**History reads** — One branch per side, each on its own (wallet, seq DESC) index of posted rows and limited to one page, merged with UNION ALL. The number of ledger rows read does not grow with history or with denied transfers, which anyone can address to a wallet. TestHistoryIndependentCost counts them.

Read balance and first page in a single SQL statement or a short read-only repeatable-read transaction. A single requested page is consistent. Separate requests can see newer activity.

## Single writer, one short transaction

Use one schema-qualified VOLATILE PL/pgSQL function `app.send(p_actor uuid, p_key uuid, p_target text, p_amount bigint, p_pin_version integer)` returning one row with `outcome text, decision_id uuid`. Return key_reused and NULL id on mismatch. Validate actor, key, handle syntax and range again. Owner-controlled SECURITY DEFINER functions use fixed `search_path = pg_catalog, pg_temp`, fully qualified objects, no dynamic SQL. Revoke PUBLIC EXECUTE within the creating transaction. Grant only the required send execution to runtime. Restrict the trigger function too. Use a non-superuser owner with the necessary object rights. Prove grants with actual app-role calls.

1. Go resolves the sender from the session and checks the expected-actor header. Begin an explicit READ COMMITTED transaction. Set local bounded lock and statement timeouts below the HTTP deadline. Pass typed values using parameters. No external calls in the transaction.
2. In the function, resolve the immutable handle once. If absent, remember that observation. For an overlapping signup, an earlier not-found observation is a valid outcome. Create the decision ID. Lock existing wallet rows for actor and resolved recipient in ascending UUID order with SELECT … ORDER BY id FOR NO KEY UPDATE, but leave out a recipient that is marked as busy. FOR UPDATE would block the foreign key check of the insert and deadlock with a busy wallet that pays back. Consume all rows. Then refuse with WS001 if a write stop is open. Require actor and any resolved wallet to exist. Missing account for an existing user is an internal error. For unknown or self, still lock the sender.
3. **After the wait, in a separate SQL command**, read (debit = actor, k = key) for kind send. Same target and amount return the original outcome and ID even if funds changed. Different fields return key_reused. Do this before any new business decision. Two requests with different recipients still share the sender lock.
4. For a new key, compare the PIN version with the current one. If the user has no PIN, or the version is missing or old, raise `PN001` and store nothing. The PIN itself was compared in Go before this transaction, because hashing under a wallet lock would hold up everyone paying that wallet. Then resolve self or missing-recipient rejection. Otherwise read the sender's stored balance in a **fresh command** using the same transaction. If the row is too small, add the committed shards without locking them. Decide insufficient_funds or posted. For a posted transfer, lock in one statement, ordered by wallet and shard, the shard of a busy recipient and, only if the row was too small, all shards of the sender. Then move the sender's shards into the row in one statement. After that wait, look again for a write stop and a changed PIN version, because payers of a busy wallet queue there. All waits end before the insert takes `seq`. Insert exactly one final decision with the matching shape. Never swallow a uniqueness error. Treat an unexpected conflict as a failed transaction, then resolve by the original key.
5. Commit in Go before replying. A failed function or explicit rollback persists nothing. On known rollback such as 40P01 or 40001, retry the entire unit at most twice with bounded jitter, original key and remaining deadline. On lock timeout, unknown COMMIT or network loss, expose uncertainty. Use a fresh connection for status. Absence alone cannot prove rollback while another transaction is in flight. The client can explicitly retry the identical request.

**Receipt and cancellation** — Return the stored ID and outcome from the function. In the transaction read the immutable receipt by ID, actor and key for 201/422, including replays. Fail closed if it is absent or inconsistent. Release the HTTP response only after confirmed commit. Use the same bounded transaction helper for signup. pgxpool cancellation during work requires explicit cleanup. Defer rollback with a short independent cleanup context, handle already-closed transactions, and ensure bad connections are discarded. After an ambiguous send commit, look up the original actor/key on a fresh primary connection. Verify immutable fields before returning a known decision. Otherwise use 503 if the client remains connected. An absent record while the transaction may finish is inconclusive.

**Ordering** — Allocate seq on insert only after taking the required locks. Keep CACHE 1, disallow sequence resets or preallocation. Use per-wallet order only. For older pages, resolve the posted cursor to seq for the requester in the page snapshot. Do not expose sequence numbers. Keep the first-page balance on screen when appending historical pages. A refresh replaces the full list and balance together. A credit to a busy wallet can become visible after one with a higher `seq`. If an older page holds an entry from the last 5 s before the first page was read, the page shows no derived balance on older entries, because it could be wrong.

**Why it works** — Every pair of spends from the same wallet shares at least the sender lock until commit. Once the second writer obtains it, separate statements inside a VOLATILE function at READ COMMITTED see the committed predecessor. A second 600,000 debit sees only 400,000. The same ordering serializes incoming credits for that wallet, unless it is marked as busy. Then credits to different shards commit in any order. That is safe because a payment out counts only committed credits and takes its `seq` afterwards, so every credit it relied on has a lower `seq`, and one it did not see can only add. One statement which waits on a row and also sums the journal can use a stale snapshot. Do not collapse these steps into a CTE or change isolation without rerunning RACE-01. Unique keys limit duplicate decisions. They do not prevent overspending under different keys. An ordered lock protocol reduces, but cannot rule out, all deadlocks.

**Limits of trust** — The database enforces shapes, uniqueness and the spending rule for this writer. A shared application credential cannot prove who is at the keyboard. A compromised application with EXECUTE could supply a different actor. The session boundary, authorization tests and secret containment matter. The owner can change the schema. No tamper-proof claim.
