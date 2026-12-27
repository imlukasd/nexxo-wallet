<!-- nexxo-fp: e2c2031f -->
# Extensions after the first release

Proposals, first written on 2026-12-24 against `a171cd1`. The candidate chose the PIN as the next task. It is built and live since 2026-12-24. On 2026-12-25 the candidate decided to build the busy wallet too. It is built, measured and merged, and not live. On 2026-12-26 the candidate asked for payments to several people with one confirmation. Deposits are optional.

| Task | Goal | Status |
|---|---|---|
| [AUTH-005](#auth-005--transfer-pin) | Each new transfer needs a six-digit PIN | Done |
| [MONEY-007](#money-007--busy-wallet-with-sharded-credits) | Payers on different parts of one wallet do not wait for each other | Built, not live |
| [MONEY-009](#money-009--pay-several-people-with-one-confirmation) | One PIN pays up to 20 people, all or nobody | Built, not live |
| [WEB-004](#web-004--the-page-for-several-people) | The page for MONEY-009: write, review and recover a list | Built, not live |
| [MONEY-008](#money-008--simulated-deposits-optional) | Money enters through a simulated bank, not a button | Optional |

## Rules for all of them

- `main` stays submittable. Work on a branch per task and merge only when every group of `scripts/check.sh`, the web checks and an independent review pass. An unfinished task is dropped, not merged.
- They all touch money, sessions or migrations, so they use the Standard tier: separate approvals for the brief, the failing tests, their commit and the final result.
- Values marked **D** are recommendations. The candidate confirms or changes them in the brief.
- Migrations only go forward. The previous image must keep running on the new schema without losing a guarantee. Take the next free number at the time of work: the PIN takes 009 and 010.
- Load and fault tests run on disposable databases, never on the live link.
- After a merge, RELEASE-002 needs a new deployment and its live checks again, because they count for one revision only.

---

## AUTH-005 · Transfer PIN

**Problem.** Whoever holds an unlocked device with a signed-in page can empty the wallet. The session proves who signed in, not who is sending now.

**Result.** Every new transfer needs the owner's six-digit PIN, and the first one needs a PIN to be set. Five wrong tries in a row lock it until the owner sets a new one with the password. A user without a PIN can still sign in, read the wallet and receive money.

**Not covered.** Malware on the device, a stolen password (it can replace the PIN), and a copied database: a hash cannot protect one million possible values. There is still no recovery of a forgotten password and no second factor.

### Decisions

The candidate approved these on 2026-12-24. D1 and D5 replace an earlier draft in which the PIN was opt-in and could be removed.

| | Decision | Why | Cost |
|---|---|---|---|
| D1 | A PIN is required before the first transfer | With an opt-in PIN the problem stays open for everyone who skips it | One more step before the first transfer, and a setup step in older tests |
| D2 | Needed for every new transfer, at any amount | One rule to explain and test. A threshold invites many small transfers | One more step per transfer |
| D3 | Six digits. Refuse one repeated digit and straight runs such as 123456 or 654321 | The most guessed values | A short list, not a full one |
| D4 | Five wrong tries in a row lock it, with no timer | A thief cannot wait for new guesses | Someone at the open session can lock it. Each correct PIN of the owner allows up to four more guesses |
| D5 | Setting and replacing need the password. It cannot be removed | A stolen session alone must not choose the PIN | None beyond typing it |
| D6 | A repeated request with a decided key needs no PIN | It moves no money, and lost-reply recovery must keep working | The receipt stays readable to the session, as today |
| D7 | The page shows how many tries are left | The owner should not lock the PIN by accident | Someone at the open session sees it too |
| D8 | Every request that hashes waits at most one second for a slot | Only two hashes run at once. The first version let only transfers wait, and under load they kept nearly every sign-in out. The candidate chose one queue for all on 2026-12-24 | A waiting request holds memory for that second |
| D9 | The PIN travels in the transfer request, without a separate approval token | Key, recipient, amount and PIN arrive together, so an approval cannot be reused for another payment | Splitting auth from the ledger, approving on another device or adding factors would need an intent and a single-use approval |

### Design

**Storage, migration 009 (auth).** A new table, so that no request updates `app.users`:

```sql
app.transfer_pins (
    user_id uuid PRIMARY KEY REFERENCES app.users (id),
    pin_phc text    NOT NULL,   -- Argon2id, same parameters as passwords
    version integer NOT NULL,   -- grows with every change, never reused
    tries   integer NOT NULL,   -- since the last correct one, 0 to 5, 5 means locked
    counted integer NOT NULL    -- all tries of this version, so each has its own number
)
```

`wallet_app` gets SELECT only. All writes go through SECURITY DEFINER functions with a fixed `search_path`, as in 007:

| Function | Does |
|---|---|
| `app.set_pin(digest, auth_version, phc)` | Checks `app.live_sessions` and the version like `app.change_password`. Stores the hash, raises `version`, sets `tries` to 0 |
| `app.reserve_pin_try(user)` | One UPDATE: adds a try if fewer than five, returns the hash, the version and the number of this try. No row means locked or not set |
| `app.clear_pin_tries(user, version, try)` | After a correct PIN, settles this try and all earlier ones. Later tries still count. A locked PIN opens only if this was the last try |

**The database enforces it, migration 010 (money).** `app.send(uuid, uuid, text, bigint, integer)` takes the PIN version that was checked. In this order: lock the wallets, check the write stop, look up the key, **then** compare the PIN version, then continue as today. A missing PIN, or a missing or different version, raises SQLSTATE `PN001` and stores no decision. The four-argument function stays for the previous image: it refuses a user who has a PIN and still serves one who has none. Revoke it once that image is no longer needed.

**Request path.**

1. The guard checks session, actor and the 20 per minute limit. Then key and body, with the new optional `pin`.
2. If this actor and key have a decision, call `app.send` without a version. It returns the stored receipt or 409.
3. Otherwise refuse a PIN that is not set, locked or missing from the request.
4. Take a hash slot, reserve a try and commit it, verify, clear the tries.
5. Call `app.send` with the verified version.

`internal/money` must not import `internal/auth` (`check.sh boundaries`). `cmd/wallet` passes the check in as a function, and the shared errors live in `internal/edge`.

**API.** `api/openapi.yaml` is the contract.

| Route | Change |
|---|---|
| `GET /v1/pin` | New. `{"state":"none" \| "active" \| "locked","triesLeft":0..5}`. Must not extend the session |
| `POST /v1/pin` | New. `{"password","pin"}`, sets or replaces, 204 |
| `POST /v1/transfers` | Optional `pin`. New 403 codes `pin_not_set`, `pin_required`, `pin_incorrect` and `pin_locked` |

A wrong password answers 422 `wrong_password` and counts as a guess, exactly like the password change. A malformed or weak PIN answers 400.

**Page.** The review step asks for the PIN. Without one it first asks to set it, then returns to the same transfer. The account panel replaces it and explains the way out of a lock.

### Traps found while reading the code

- **A false ledger alarm.** Returning a new outcome without an ID makes the previous image answer `integrity_error`, which stops all writes. Raise `PN001` instead: the previous image then answers 503 for that user and never skips the PIN.
- **`PN001` is a certain refusal.** The transaction rolled back, so the current image answers 403 `pin_required` and logs `pin_changed`. The default 503 would tell the page that the money may have moved.
- **403 means "sign in again" to the page.** `web/src/features/transfer/session.ts` turns every 403 into `reauth`. Handle the four codes before that branch. On a first attempt nothing was sent, so clear the pending transfer. On a retry the earlier attempt may still commit, so keep its key.
- **The PIN must not be stored.** The pending transfer lives in browser storage as `version actor key to amount`. Never add the PIN there, to a log, an error or a URL. After a reload the page asks again.
- **The PIN is not part of the intent.** Same key, recipient and amount with another PIN is still the same transfer.
- **Reserve before hashing.** Checking the counter first and adding afterwards lets parallel guesses pass the limit. Take the hash slot before reserving, so a busy server does not use up a try. It answers 429, as sign-in does.
- **A client that leaves must not cost a try.** `withHashSlot` reports the canceled request instead of the match. Clearing the tries needs a context of its own, or five lost connections lock an owner who typed the right PIN.
- **A slow correct try must not reopen a lock.** Once five tries are open, only the last of them may settle the count.
- **Right PINs sent together must not add up to a lock.** The review found this. Number every try, settle by number, and keep the hash slot until then, so at most two tries are open at once.
- **In-memory limits are not enough.** A restart clears them. The five tries live in the table.
- **Lists of known things.** `runtimeSQL` in `cmd/wallet/ready.go`, `routes()` in `main.go`, `knownRoute` in `internal/edge/http.go`, `scripts/ops001/` and the callable functions in `test/money/send_test.go`.

### Expected results, to write as failing tests first

| Case | Situation | Expected |
|---|---|---|
| PIN-01 | No PIN set | 403 `pin_not_set`, no decision. Reading and receiving still work |
| PIN-01 | Field missing, wrong or right | 403 `pin_required`, 403 `pin_incorrect`, 201. The refusals leave balances and the number of decisions unchanged |
| PIN-01 | Wrong PIN, then the right one with the same key | One decision, one debit |
| PIN-01 | Reply lost after success, then repeated without a PIN, or while locked | The original receipt, no second debit |
| PIN-01 | Decided key with another amount and no PIN | 409 |
| PIN-01 | PIN replaced after it was verified but before `app.send` | `PN001`, no decision |
| PIN-01 | Four-argument `app.send` | `PN001` for a user with a PIN, and no write stop appears. Unchanged without one |
| PIN-02 | Twenty parallel wrong PINs | At most five are compared, then `pin_locked` |
| PIN-02 | Locked, then the app restarts, then the right PIN | Still `pin_locked` |
| PIN-02 | New PIN with the password after a lock | Works. The old PIN fails |
| PIN-02 | Four wrong, one right, four wrong | Not locked |
| PIN-02 | Right PIN, but the client leaves during the check, five times | Not locked |
| PIN-02 | A correct try finishes after later wrong tries reached five | Still locked |
| PIN-02 | Another user's session, wrong password, ended session, weak PIN | Refused, nothing changed |
| PIN-02 | Capture logs and browser storage | No PIN and no hash. Each refusal has a request ID and a cause |

Browser tests: set a PIN during the first transfer, a wrong one, a locked one, a retry of an uncertain transfer, keyboard only and a small screen.

Planted faults that must be caught: skip the check in SQL, compare before the key lookup, add the try after hashing, clear the tries without a condition, clear them with the request's context, write the PIN into the pending record, drop the key when a retry is refused.

### Steps

1. This plan and branch `auth-005`.
2. Contract, then failing tests for PIN-01 and PIN-02 with the changes to older tests. Show them, then commit after approval.
3. Migrations 009 and 010 with the database tests.
4. `internal/auth`, `internal/money`, `internal/edge`, `cmd/wallet`.
5. The page and its tests.
6. All check groups, planted faults, then the read-only `wallet-reviewer`.
7. Update README (limits, what the project does), `architecture.md` (including D9), `security.md`, `product-spec.md` and the task log.
8. With separate approvals: merge, push, run the Railway `jobs` service **before** the new app image, deploy, repeat the live checks.

Older tests gain a PIN in their setup, new version numbers and new function names. What they expect of the money does not change.

**Done when** both cases pass on one revision, every group passes, the review has no open finding and the candidate can explain why the key is looked up before the PIN and why a try is counted before hashing. If step 6 is not finished by noon on 2026-12-26, the branch is not merged, RELEASE-003 stops waiting for it and `main` is submitted.

---

## MONEY-007 · Busy wallet with sharded credits

**Problem.** `app.send` locks both wallets until it commits. Everyone paying the same wallet, such as a shop, waits in one queue. "Hot wallet" here means a busy balance, not crypto key storage.

**Result.** The owner can mark a wallet as busy. Payments to it then go to one of 64 parts of its balance, so payers on different parts do not wait for each other. The part is random, so two payers can still meet in one. The balance on screen, the receipts and the spending rule stay exactly as they are.

**Not covered.** The database as a whole, PIN hashing, and what a real shop also needs: a delay between payment and payout, refunds, chargebacks and fees.

On 2026-12-25 the candidate saw the measurements below and decided to build this. They approved D1 to D13 the same day, after this plan was compared with the code again. The code is on branch `money-007`. No live wallet is marked.

### Two bottlenecks, one behind the other

Every transfer passes two narrow doors. The slower one decides the speed and hides the other.

```
request -> check the PIN (Argon2id, 2 at once) -> lock the wallets, post, commit
           limit of one server                    limit of one wallet
```

Transfers per second, median of three runs on one laptop, simulated money, PostgreSQL 18.6 with fsync on:

| Paying at once | Ledger step only: one wallet | Ledger step only: a wallet each | Whole request: one wallet | Whole request: a wallet each |
|---|---|---|---|---|
| 4 | 583 | 1,604 | 70 | 68 |
| 16 | 514 | 3,850 | 67 | 69 |
| 64 | 396 | 4,740 | 67 | 68 |

- **Today hashing hides the lock.** A whole request is as fast to one wallet as to many. With 16 hashes at once instead of 2 it reached 145 and 148, still without a difference.
- **More servers remove the first limit and expose the second.** Hashing is independent work, so each server adds capacity. The lock is shared by all servers, and more payers make it slower: 583 falls to 396. By these numbers about six servers would fill one wallet.
- **Only one wallet is limited.** Traffic spread over many wallets does not meet this lock.
- **Distance matters.** With a delay of at least 1 ms added to every message to the database, one wallet fell to 108 at 64 payers, because the lock is held while the messages travel.

So this change makes no transfer faster on today's single server. It removes the limit that adding servers cannot remove. Before a second server, the request limits must also leave the memory of one process.

### Approaches compared

| Approach | Gain | Cost | Decision |
|---|---|---|---|
| Post credits to the busy balance later, in batches. [Modern Treasury](https://docs.moderntreasury.com/docs/handling-concurrency) applies them within 60 seconds and keeps conditional debits synchronous | Hardly any contention | Money appears late, and a worker must run and be watched | Next step when shards are not enough |
| Split the balance into parts | Money appears at once, no worker | A payment out may have to collect the parts | **Chosen** |
| Reserve amounts inside the database, as [Oracle](https://docs.oracle.com/en/database/oracle/oracle-database/23/adfns/using-lock-free-reservation.html) does | No row lock until commit | PostgreSQL has no such feature | Not available |
| Retry on a version conflict | Simple | Wastes the most work exactly when a wallet is busy | Rejected |

They share one idea: money going out needs a strict check, because it can overdraw. Money coming in cannot, so it needs no queue.

### Decisions

| | Decision | Why | Cost |
|---|---|---|---|
| D1 | Credits are visible and spendable once committed, as today | No new state to explain | None |
| D2 | 64 shards per busy wallet. First 16, changed by the candidate on 2026-12-25 after the final code was measured | 16 was chosen because a payment out locks every shard. The measurement below showed the opposite: with 64 people paying at once, 64 shards were faster for payments in and out. With 4 or 16 people there is little difference | A balance adds up 64 rows instead of 16 |
| D3 | The owner marks a wallet by hand. None is marked on the live link without a separate decision | An automatic switch needs a tested signal first | Someone must look |
| D4 | The last byte of the decision ID picks the shard | `app.send` and the trigger work out the same shard without passing it on | The ID must exist before the insert |
| D5 | A payment out uses the wallet row. Only if that is too small, it empties all shards into it, in one statement | Most payments out touch no shard of the payer | That one payment briefly holds up all payers |
| D6 | Compare with the unlocked total first. If it is too small, refuse without locking a shard | Refused payments must not slow a shop down | One more read, only when the row is too small |
| D7 | All transfers lock wallets with `FOR NO KEY UPDATE` | Needed for correctness, see the first trap | Many payers share a lock on the row of the busy wallet. PostgreSQL records them in a multixact, which vacuum must clean up |
| D8 | Two new tables, and `app.accounts` keeps its columns | No table is rewritten, and older tests check those columns | One extra lookup per transfer. The migration waits for open transfers and briefly holds up new ones |
| D9 | Two hashes at once stay as they are | Another problem with its own memory limits | The gain is not visible on one server |
| D10 | The page hides "balance after" on older pages that hold an entry from the last 5 s before the first page was read | It undoes entries from the balance of the first page. A credit that became visible later would make older numbers wrong, and no number is better than a wrong one | Rarely, a number is missing until the next refresh |
| D11 | The recipient's shard is locked before the insert | `seq` is taken only after the lock waits, as [architecture.md](architecture.md) requires | The shard is held slightly longer |
| D12 | A payment that is repeated after a deadlock writes a log line with its request ID | Silent retries would hide a fault in the lock order | None found |
| D13 | `scripts/release/mark-busy.sh` marks a wallet | One tested command instead of typed SQL | One more script |

### Design

**Storage, migration 011 (money).**

```sql
app.busy_wallets   (wallet uuid PRIMARY KEY REFERENCES app.accounts, shards smallint)   -- 0 to 64, never demo cash
app.balance_shards (wallet uuid REFERENCES app.busy_wallets, shard smallint,
                    balance bigint CHECK (balance >= 0), PRIMARY KEY (wallet, shard))
```

`wallet_app` gets no right on either. `app.mark_busy(wallet, shards)` is for the owner role only. It locks the wallet row first, so no shard appears while a payment out empties them. It creates missing shard rows and never deletes one. `shards = 0` sends new credits to the wallet row again. Existing parts still count.

**Balance** of a wallet = its row + **all** its shard rows, marked or not. `app.wallets` returns that sum as `bigint`, because PostgreSQL refuses to replace the view with another type. Reading a balance needs no change in the application.

**`app.decide_send`, in this order:**

1. Resolve the recipient and read whether it is busy. Create the decision ID.
2. Lock the payer's row, and the recipient's row only if it is not busy, by UUID with `FOR NO KEY UPDATE`.
3. Write stop, key lookup, PIN version and the opening entries of both wallets, unchanged.
4. If the payer's row covers the amount, continue. Otherwise add the committed shards without a lock. If that is too small, refuse.
5. Lock **in one statement, ordered by wallet and shard,** the shard of a busy recipient that this payment will use and, only if the payer's row is too small, all shards of the payer. Then set the payer's shards to zero and add their old values to the row, in one statement with `RETURNING old.balance`. After the lock wait, look again for a write stop and a replaced PIN.
6. Insert the decision. The trigger `app.apply_posting` debits the row and credits the recipient's row or shard. It stays the only place that applies an entry.

Step 5 writes no ledger entry, because the wallet's total does not change.

### Invariants

1. Row + shards = the balance computed from the ledger, in every snapshot.
2. No row and no shard is negative.
3. One key, one decision. Both sides of an entry commit together.
4. Money that is not committed cannot be spent.
5. In `seq` order no wallet ever goes below zero.

**Why 5 still holds** although credits now commit out of order: a payment out sees only committed credits, and each took its `seq` before it committed. The payment takes its own `seq` after that read, so every credit it relied on has a lower number. Unseen credits with a lower number only add. Payments out of one wallet still wait for each other. This needs `CACHE 1`.

**Why 4 needs no second refusal:** only the wallet's own payments out empty its shards, and those hold the wallet row. Between the unlocked sum and the lock the shards can only grow.

### Traps

A throwaway prototype of this design confirmed the first three.

- **`FOR UPDATE` deadlocks.** The foreign key of `app.decisions` takes [`FOR KEY SHARE`](https://www.postgresql.org/docs/current/explicit-locking.html) on the recipient's row, which `FOR UPDATE` blocks. With a busy and an ordinary wallet paying each other, five seconds gave 1 posted transfer and 91 deadlocks. With `FOR NO KEY UPDATE`: 2,658 and none.
- **Two busy wallets that pay each other deadlock** if each locks only its own shards and leaves the credit to the trigger. A random load of five seconds did not show it. A forced order did, both times. The single ordered lock in step 5 passed both. The test must force the order.
- **The ledger check of an older image raises a false alarm.** It compares the wallet row alone, reports a fault and **stops all writes**. After a wallet is marked, never run an older `jobs` image. Its restore would also refuse a good backup. The older app reads `app.wallets` and is unaffected: the image of `e57304d` was run once on schema 11 with a busy wallet.
- **The repair in [local-development.md](local-development.md#when-writes-stop) would count shard money twice.** It writes the whole ledger total into the row. It must also set the wallet's shards to zero in the same transaction. Similar statements are in `scripts/ops001/resume.sh` and `scripts/ops001/restore.sh`, where no wallet has shards.
- **Emptying shards in two steps can lose money.** If the owner adds shards at that moment, a credit can reach a new one between the sum and the reset. In a small copy, 1,000,000 was left of 1,050,000. One statement and the lock in `app.mark_busy` prevent it.
- **The `FOR UPDATE` deadlock depends on the IDs.** Between a busy and an ordinary wallet it needs the busy one to have the lower UUID. A test with the other order stays green.
- **No test protects the `ORDER BY` in step 5.** Without it the suite stays green, because PostgreSQL happens to read the rows in the same order. Only the `ORDER BY` guarantees it.
- **Looking at the row alone refuses money that the shards hold.** A test with many payers stays green, because the total is right.
- **A mark that changes during a transfer** can make the trigger choose another shard than step 5 locked. The money stays right, but the order is no longer guaranteed. `internal/money` already retries a deadlock.
- **Payers of a busy wallet queue after the checks.** An ordinary wallet makes them wait before the stop and the PIN version are read. Without a second look, a payment that waited for a shard posted after a stop or with a replaced PIN. The independent review found it. Step 5 looks again.
- **History order.** A credit can become visible after one with a higher `seq`. It then appears on refresh, like any new entry. Older pages must neither repeat nor lose an entry that existed at the first page. The page also derived wrong older balances from it: in a run of `ledger.ts`, 1,240,000 instead of 1,290,000. See D10.
- **Backups from before 011** have no shard table. `reconcile.sql` must check for it, as it does for `app.wallets`.
- **Lists of known things.** The table list and the version in `cmd/wallet/ready.go`, the comment on `seq` in `reconcile.sql`, the runners and fixtures that name the last migration, `scripts/ops001/migrate.sh` and `ready.sh`, which invent a migration 11 of their own, and the case count in `docs/invariants-and-tests.md`.

### Expected results, to write as failing tests first

| Case | Situation | Expected |
|---|---|---|
| HOT-01 | 200 parallel credits to one busy wallet | Exact total, one decision each, ledger check clean |
| HOT-01 | A second payer while the first has not committed | It does not wait when the shards differ. To an ordinary wallet it still waits |
| HOT-01 | Wallet row 0, shards 1,000,000, pay 1,000,000 | Posted, all shards zero |
| HOT-01 | Two payments of 600,000 with 1,000,000 in shards | One posted, one `insufficient_funds` |
| HOT-01 | A credit has not committed and the shop spends it | Refused. After the commit a new key succeeds |
| HOT-01 | A refused payment by or to a busy wallet while a shard is locked | Answers without waiting |
| HOT-01 | Same key repeated, also after the wallet was marked or unmarked | The first result, one entry |
| HOT-02 | Two busy wallets pay each other in the forced order, both directions | Both posted, no 40P01. One attempt each, so a retry cannot hide it |
| HOT-02 | A busy and an ordinary wallet pay each other, in a forced order with the busy UUID lower and higher, then in a mixed load | No 40P01 |
| HOT-02 | The owner adds shards while a payment out empties them | The owner waits, and no money is lost |
| HOT-02 | Read all balances during a mixed load | Every snapshot holds wallets × 1,000,000, none negative |
| HOT-02 | One shard changed by hand, or missing | The ledger check reports it and stops writes |
| HOT-02 | Writes stop, or the PIN is replaced, while a payer waits for a shard | Refused, nothing stored |
| HOT-02 | Repair, backup and restore with money in shards, and a backup from before 011 | Right balances, check clean |
| HOT-02 | Runtime role reads or writes the new tables, or marks a wallet | Refused |
| HOT-02 | Page through the history while credits commit out of order | No repeated or lost entry of the first snapshot, and no wrong balance after an older entry |
| HOT-02 | A payer waits for a shard | Its `seq` is not taken yet |
| HOT-02 | A shard stays locked past the limit, and a payment is repeated after a deadlock | 503 and one log line. One log line and one entry |

Planted faults that must be caught: `FOR UPDATE`, only the payer's own shards locked, the wallet row alone compared, shards not set to zero, the sum read before the lock and used after it, `app.mark_busy` without its lock, the shard locked only in the trigger, a view without shards, and a ledger check without shards.

**Speed** is measured, not asserted in CI. `sh test/hot/measure.sh 3` runs the real transfer route on the final code, without PIN hashing and without the limit of 20 sends a minute, which would both hide the lock. Transfers per second, median of three rounds on one laptop that was not fully idle:

| Paying at once | Ordinary wallet | 16 shards | 64 shards | A wallet each |
|---|---|---|---|---|
| 4 | 598 | 1,357 | 1,319 | 1,405 |
| 16 | 537 | 2,723 | 2,801 | 3,124 |
| 64 | 519 | 2,973 | 3,450 | 4,205 |

Even with 64 shards most of 64 payers meet somebody in a shard now and then, because the shard is random. Their p95 was 35 ms, against 366 ms for the ordinary wallet and 23 ms for a wallet each.

A payment out of that wallet while 64 people pay in, 17 to 30 per round. With shards, each one had to empty them, except the first of all, which the row covered. One to five attempts per round found no new money and were refused. They are not in the times. The ordinary wallet paid 1 VND and had nothing to collect, so its row is only a reference:

| Wallet | p95 in each round | Median |
|---|---|---|
| Ordinary | 189, 463 and 400 ms | 400 ms |
| 16 shards | 213, 175 and 318 ms | 213 ms |
| 64 shards | 143, 147 and 123 ms | 143 ms |

**Migration 011** took 37 ms with 200,000 wallets, before the second look at the stop and the PIN was added to the function. With a transfer left open it gave up after 5 s and the schema stayed at version 10.

### Operability

- **Locks.** A payer holds its own row and one shard from just before the insert to the commit. A payment out that needs the shards holds all of them. The statement timeout of 2.5 s bounds the whole call, because the lock timeout of 2 s applies to each lock and 64 of them may be needed. A timeout on a shard must be answered and logged like one on a wallet, with a test.
- **Growth.** A balance reads at most 64 shard rows. Nothing grows with history.
- **When to mark.** Watch the credits per wallet among the latest decisions, bounded by `seq`, and lock waits in `pg_stat_activity`. Mark a wallet before it reaches half of the measured limit of the host it runs on. Nothing sends an alert today.

### Steps

1. This plan and branch `money-007`.
2. The brief with D1 to D13, then failing tests for HOT-01 and HOT-02. Show them, then commit after approval.
3. Migration 011, then `reconcile.sql`, `cmd/wallet/ready.go`, the repair guide and `scripts/ops001/`.
4. A measurement script in the repository, outside `check.sh db` because that group fails on a skipped test, so the tables above can be repeated on the final code.
5. All check groups, planted faults, the previous app image on schema 11, then the read-only `wallet-reviewer`.
6. Update README, `architecture.md`, `security.md` and the task log with the numbers of the final code.
7. With separate approvals: merge, push, run the Railway `jobs` service **before** the new app image, deploy, repeat the live checks. Marking a live wallet is one more decision.

**Done when** both cases pass on one revision, every older money suite passes with unchanged expectations (one exception, approved on 2026-12-25: a write through `app.wallets` now fails with `0A000` instead of `42501`, and a second write proves the missing privilege), the review has no open finding, the final code is measured again, and the candidate can explain which bottleneck this removes, which it does not, and why money out needs a stricter lock than money in.

---

## MONEY-009 · Pay several people with one confirmation

**Problem.** Paying five people for a dinner takes five transfers and five PINs. If the third fails, two were paid and the payer has to work out what is left.

**Result.** The payer writes 2 to 20 lines, sees the total and enters the PIN once. Everybody receives the written amount, or nobody receives anything.

**The page (WEB-004) must** keep every line after a refusal and mark the bad ones, keep a draft across a reload, check each name while it is typed, and lock the list while a result is unknown. Only a confirmed refusal opens it again, and the corrected list is a new intent with a new key. Editing earlier could pay everybody twice.

**Not covered.** Partial payment, more than 20 lines, saved groups, schedules and money that leaves this wallet. The page is WEB-004. The plan was to merge both together. On 2026-12-26 the candidate decided to merge this part first, so for one day batches existed only in the API.

### Why all or nobody

Banks usually report each line on its own, because another bank can refuse one line and accept the next. Nobody outside can refuse here: every wallet is in this database and handles never change. A wrong recipient is found before any money moves. Too little money, a replaced PIN and a write stop concern the payer, so they concern every line.

Paying as much as possible would let the order of the lines decide who is paid. With 380,000 VND and lines of 250,000, 120,000 and 30,000, one order leaves out the third person and the reverse order leaves out the first.

This would change with an outside bank, with hundreds of lines, or with recipients that can be blocked. The next step then is to reserve the total first and settle line by line.

### Decisions

The candidate confirmed B1 on 2026-12-26 after weighing it against partial payment, and asked to continue with the brief that holds the others.

| | Decision | Why | Cost |
|---|---|---|---|
| B1 | All or nobody, without a mode switch | See above | One dong short refuses the whole batch |
| B2 | 2 to 20 lines | Bounds how many wallets one transaction locks | Larger groups need several batches |
| B3 | At most 1,000,000 VND in total | One PIN approves no more money than today | The same |
| B4 | Each recipient once, otherwise 400 | A repeated name is usually a mistake | The payer adds the amounts up |
| B5 | An unknown recipient or the payer answers 422, is stored, and all bad lines are named at once | A transfer stores its refusal too. One correction is enough | A new outcome, `line_refused` |
| B6 | One key belongs to one batch or one transfer. The other use answers 409, also without a PIN | Two tables have two unique constraints that do not know each other | One more lookup in `app.decide_send` |
| B7 | Lines are compared in their order | Simple, and the page resends what it stored | Another order needs a new key |
| B8 | At most 60 lines a minute for keys that are not decided yet, counted after the PIN, also when the attempt then fails | Each line tells whether a handle exists. Counting requests alone would allow 400 | Three full batches a minute |
| B9 | A recipient sees an ordinary payment | What others received is not their business | They cannot ask about a batch |
| B10 | A new function. `app.decide_send` keeps its logic | It is the most tested code of the project | Two functions can drift apart. A test compares a batch of one with a transfer |

### Design

**Storage, migration 012 (money).**

```sql
app.batches     (id, debit, k, total, line_count, outcome, recorded_at)   -- UNIQUE (debit, k)
app.batch_lines (batch_id, line, target, amount, problem, decision_id)    -- PRIMARY KEY (batch_id, line)
app.batch_receipts                                                        -- view, all that the runtime may read
app.send_batch(actor, key, targets[], amounts[], pin_version) RETURNS (outcome, batch_id)
```

Each paid line is an ordinary row of `app.decisions` with its own ID and a key made by the server. The journal, the postings, the balance trigger and the history do not change. A refused batch stores its lines and no decision.

**`app.send_batch`, in this order:**

1. Check the arguments, resolve every recipient, create the decision IDs and so the shards.
2. Lock the payer and all recipients that are not busy, by UUID, in one statement.
3. Write stop, key lookup among batches and transfers, PIN version, opening entries.
4. Refuse if a line can never be paid. Then compare the **total** with the row, and with the shards if the row is too small.
5. Lock all shards that are needed in one statement by wallet and shard. Look again for a stop and a replaced PIN. Empty the payer's shards into the row.
6. Insert the header, the lines and the decisions. The caller commits once.

### Traps

A throwaway copy of the database with the real migrations showed the first four on 2026-12-26.

- **A loop over `app.send` in one transaction is not all or nobody.** It returns `insufficient_funds` as a normal result. From 1,000,000 VND, lines of 600,000, 600,000 and 300,000 paid the first and the third.
- **The same loop deadlocks** when two batches name the same people in opposite order.
- **Locking the ordinary wallets first is not enough.** Two batches to two busy wallets still deadlocked at the shards.
- **A slow recipient holds up others.** While a batch waits for one wallet, people who pay its other recipients wait too: 1,016 ms against 15 ms line by line. The limit of 20 lines and the timeout of 2.5 s bound it.
- **`WALLET_WRITES=stopped` works by path** in `internal/edge/breaker.go`. A route that is not listed there keeps moving money during a hold.
- **Do not add a batch ID to `/v1/wallet`.** The page accepts only the exact set of fields, so an open page of the previous version would call the wallet damaged.
- **The previous app image** shows the lines as ordinary payments but has no route to look a batch up.

The independent review found two more:

- **A lost commit can meet a decision with another ID.** The connection breaks before the commit, a repeat of the same key is decided first, and the lookup finds that one. The first version took it for a damaged ledger and stopped writes for everybody. It now answers 503 like a transfer, and the next repeat returns the stored result.
- **Two new foreign keys can deadlock with live traffic.** Migration 012 needs accounts and decisions. With a pause between its two tables it failed under load. It now locks accounts first, as every writer of decisions does.

### Measured

One laptop, PostgreSQL 18.6 in a container, 1,000 wallets, 20 lines per batch, 4 s per cell, two rounds on 2026-12-26. Only the ledger step, without HTTP or the PIN.

| Payments per second | 20 single transfers | One batch of 20 |
|---|---|---|
| 1 payer at a time, different recipients | 680 and 600 | 2,585 and 2,285 |
| 8 payers, different recipients | 3,505 and 3,345 | 8,535 and 7,940 |
| 8 payers, every batch also pays one shop | 3,525 and 3,415 | 2,685 and 2,645 |
| The same, with the shop [marked busy](#money-007--busy-wallet-with-sharded-credits) | 3,435 and 3,400 | 8,455 and 8,180 |

A batch needs one commit instead of 20. In these cells it was slower only where all batches shared one ordinary wallet, because each holds that wallet until all its lines are written. Marking the wallet as busy removes this.

### Expected results, written as failing tests first

BATCH-01 and BATCH-02 in the [catalogue](invariants-and-tests.md#acceptance-catalogue): `test/hot/batch_*.go`, `test/pin/batch_test.go`, `test/money/http/batch_test.go`, `internal/edge/batch_test.go` and `scripts/ops001/batch.sh`.

Planted faults that must be caught: a loop over `app.send`, each line compared with the balance instead of the total, locks in the order of the lines, shards locked line by line, no second look after the shard wait, a refusal that rolls back, no key check on either side, swapped amounts, and a breaker without the route.

**Done when** both cases pass on one revision, the older suites pass with unchanged expectations (except the lists of functions, routes and migrations), the planted faults are caught, the previous image runs on schema 12, the speed of the final function is measured and the independent review has no open finding.

---

## WEB-004 · The page for several people

**Problem.** The server pays a key once. The page chooses the key, so a page that chooses two keys for one list pays everybody twice. A draft that survives a reload adds two ways to do that: the paid list comes back as a draft, or a duplicated tab confirms its own copy.

The candidate agreed to these decisions on 2026-12-27:

| | Decision | Why | Cost |
|---|---|---|---|
| W1 | Confirming moves the list from the draft to the pending slot | A paid list cannot come back as a draft | A refusal has to rebuild the draft |
| W2 | The key is minted with the draft | A duplicated tab sends the same key and gets the first result | If the two copies were edited differently, the later one gets 409 and that tab is blocked |
| W3 | Lists and transfers share one pending slot and one state machine. A list is stored as `version: 2` | A tab has one open payment. A page from before this change cannot read it and blocks | `session.ts` handles two kinds |
| W4 | A name is checked when the field is left or after a pause. A name that was found is not asked again until the page reloads. Somebody this user has paid in the loaded history is never asked about | 30 checks a minute are shared with single transfers | Beyond that the page only warns |
| W5 | Signing out removes the draft. An ended session keeps it | Shared devices | Signing out loses an unsent list |

**What the page cannot see.** Two tabs in which the same list was typed separately have two keys. So have two duplicated tabs that were both refused and then both corrected. The warning about a payment repeated within ten minutes is all that is left there, and it only sees the loaded history.

**Tests.** BATCH-03: `web/tests/batch*.test.mts` and `web/tests/browser/batch*.spec.ts` with simulated answers, and the last steps of `scripts/flow001/browser.sh` against a real server.

---

## MONEY-008 · Simulated deposits (optional)

**Problem.** Money appears only once, at signup. Real wallets receive it from a bank, which reports late, twice or not at all.

**Warning.** `product-spec.md` and README exclude top-ups on purpose, and the easiest check, total = wallets × 1,000,000, stops being true. A button that simply adds money would weaken the project. Build it only as an exercise in **trusting an outside message**, and change the scope text in the same commit.

### Decisions to confirm

| | Recommendation |
|---|---|
| D1 | 1 to 1,000,000 VND per deposit, at most three open requests and 5,000,000 VND a day per user |
| D2 | A simulator inside the project plays the bank. Every screen says that no real money moves |
| D3 | A request without a bank message expires after 15 minutes. A late but valid message is recorded for review, not credited |

### Design

1. The user asks for a deposit with an amount and an idempotency key. The app stores a `pending` request and returns a reference. **The balance does not change.**
2. The simulator sends event ID, reference, amount and time, signed with HMAC-SHA-256 and its own secret.
3. The app checks signature, age and size on the raw bytes, then calls `app.confirm_deposit`. That function locks the request, then the wallet, compares the amount and posts one entry of kind `deposit`: debit demo cash, credit the wallet.
4. The event ID and the request each allow one entry only. The same event again returns the first result. The same event with another amount is refused and logged.

New invariant: **total = wallets × 1,000,000 + all posted deposits.** Reconciliation must also report a deposit without a confirmed request, and a confirmed request without its deposit.

### Traps

- `apply_posting` expects two wallets for every kind except `seed`. A `deposit` entry would raise `XX001` and stop all writes.
- `decisions_shape`, the wallet page and `movement()` in `web/src/api/contract.ts` know only seed, in and out. The previous page rejects a wallet that contains a new direction.
- The bank's request has no session and no browser origin. Give it its own route outside the origin check, and exempt nothing else.
- Compare signatures in constant time. Live mode must refuse to start with a missing or demo secret.
- The evaluator's expected totals assume no deposits. Extend them separately from the implementation.

### Expected results

| Situation | Expected |
|---|---|
| Request without a bank message | Balance unchanged |
| Valid message, once and ten times in parallel | One entry, balance raised once |
| Bad signature, old message, other amount, unknown reference | Refused, logged, balance unchanged |
| Crash after commit, before the reply, then the bank repeats | One entry |
| Deposit and transfer at the same time | Both correct, never negative |
| Reconciliation with deposits, then with one planted fault | Clean, then the fault is named |

**Done when** all rows pass on one revision, the new invariant replaces the old one in README and the documents, and an independent review has no open finding.
