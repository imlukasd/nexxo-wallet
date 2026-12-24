<!-- nexxo-fp: e2c2031f -->
# Extensions after the first release

Three proposals, written on 2026-12-24 against `a171cd1`. The candidate chose the PIN as the next task. It is built on the branch `auth-005`. The other two are optional and not built.

| Task | Goal | Status |
|---|---|---|
| [AUTH-005](#auth-005--transfer-pin) | Each new transfer needs a six-digit PIN | In progress |
| [MONEY-007](#money-007--busy-wallet-with-sharded-credits-optional) | Many payers can pay one wallet without queueing | Optional |
| [MONEY-008](#money-008--simulated-deposits-optional) | Money enters through a simulated bank, not a button | Optional |

## Rules for all three

- `main` stays submittable. Work on a branch per task and merge only when every group of `scripts/check.sh`, the web checks and an independent review pass. An unfinished task is dropped, not merged.
- All three touch money, sessions or migrations, so they use the Standard tier: separate approvals for the brief, the failing tests, their commit and the final result.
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

## MONEY-007 · Busy wallet with sharded credits (optional)

**Problem.** `app.send` locks both wallets. Everyone paying the same wallet, such as a shop, waits in one queue. "Hot wallet" here means a busy balance, not crypto key storage.

**Measure first.** On a disposable database with the release image, let 1, 4, 16 and 64 connections pay one wallet, then the same number pay different wallets. Record transfers per second, p50 and p95, and lock waits. Give each run a fixed time and repeat it three times. The difference is what sharding could win.

**Stop there by default.** Publish the numbers and this design. Build it only if the candidate still wants to after seeing them. A measured limit with a reasoned design is a complete result.

### Design if built

- `app.balance_shards(wallet, shard, balance)` with `balance >= 0`, 16 shards (**D**), used only for wallets the owner role marks as busy. Others keep the current path.
- **Credit:** add to one random shard. Do not lock the wallet row.
- **Debit from a busy wallet:** lock the wallet row. If its own balance is too small, lock all its shards in shard order, move them into the wallet row, then decide. This writes no ledger entry, because the wallet's total does not change.
- **Balance** is the wallet row plus its shards, everywhere: `app.wallets`, `reconcile.sql`, `restore.sh`, `resume.sh`, the wallet page.
- **Lock order:** wallet rows by UUID, then shards by wallet and number.

### Traps

- The foreign key from `app.decisions` takes `FOR KEY SHARE` on the wallet row, which waits for `FOR UPDATE`. Debits must use `FOR NO KEY UPDATE`, or credits still queue behind them.
- Today `seq` follows the wallet lock, so it orders each wallet's history. Parallel credits can commit out of order. Prove that paging neither repeats nor loses an entry, and that the prefix check in `reconcile.sql` stays valid.
- Checking funds against the wallet row alone refuses a payment the shards could cover.
- The previous image ignores shards and would show and spend too little. Mark no wallet as busy until it can no longer be started.

### Expected results

| Situation | Expected |
|---|---|
| 200 parallel credits to one busy wallet | Exact total, no lost update |
| Credits and debits in parallel | Never negative, no deadlock |
| Balance only in shards, spend all of it | Posted, all shards zero |
| Two debits of 600,000 with 1,000,000 across shards | One posted, one refused |
| One shard changed by hand | Reconciliation reports it and stops writes |
| Same load as the first measurement | Faster for one wallet, no slower for ordinary ones |

**Done when** the measurement is logged and README states the number. If built, all rows above and every earlier money suite pass as well.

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
