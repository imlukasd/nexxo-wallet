<!-- nexxo-fp: e03b33ed -->
# Money | Stored balances and bounded history reads

Tool: Claude Code
Model: claude-opus-5-6
Task: Stop transfers and wallet reads from getting slower as history grows (findings F02 and F03 of the candidate's private audit).
Files: db/004_balances.sql, internal/money/wallet.go, cmd/wallet/ready.go, scripts/release/restore.sh, scripts/ops001/{migrate,ready,privileges,restore}.sh, scripts/flow001/browser.sh, test/money/{balance_test,provision_test,send_test}.go, test/money/http.sh, test/money/http/{cost_test,fixture_test}.go, test/auth/signup.sh, test/auth/signup/fixture_test.go, test/evals/postgres.sh, docs/{architecture,implementation-plan,invariants-and-tests,local-development}.md and this log.
Checks: All database, container, race and browser groups exited 0. No independent review and no CI run.

## Decision

On 2026-12-22 the candidate saw the measurements below, asked for both fixes and waived the brief. The candidate then approved this commit without an independent review. No push. Base 1cd5ccc6fc77651cb51cb805f144b99992979b15. No board change.

## Measurements

Disposable PostgreSQL 18.6, default settings, 16 threads, simulated VND, one session unless stated.

| Observation | Before | After |
|---|---|---|
| Send from a wallet with 1,000,000 entries | 352 to 620 ms warm over four runs | 1.0 to 1.8 ms |
| Send from a wallet with 4,752,001 entries | 1.2 to 1.4 s, below the 2.5 s timeout | not measured |
| Another payer waiting for that lock, 1,000,000 entries | 283 ms | not measured |
| First history page, 1,000,000 entries | up to 730 ms | 0.4 to 3.4 ms, the first call being the slowest |
| First history page of a nearly unused wallet | up to 563 ms | below 1 ms |

Migration 004 took about 0.8 s on 2,002,007 decisions. It locks accounts for that time.

## Change

- 004 adds app.accounts.balance and fills it from the journal under an exclusive lock. A trigger on each posted decision moves it. app.send reads it after the lock wait. A CHECK refuses a negative balance, even for the owner.
- Demo cash keeps no balance, because every signup would wait for that one row.
- History uses one index-ordered branch per side. The first page uses the largest sequence as its cursor.
- Readiness needs version 4, the balance trigger and read-only access to app.wallets.
- Restore refuses balances that differ from the journal.

## Faults found on the way

- TestHistoryIndependentCost counts ledger rows read, not time. On the old code it read 12,009 to 18,010 rows where at most 200 are allowed. Now it reads at most 44.
- A plain UNION ALL was not enough. An optional cursor condition made old pages read 6,047 rows, and an idle wallet still read 12,044 because PostgreSQL walked the index on seq alone. The query now rules that index out.
- restore.sh first rejected every backup from before 004. Fixed, and scripts/ops001/restore.sh now restores such a backup and migrates it.
- 004 first failed on a CASE inside an IF. Fixed.

Deliberate faults caught in copies: the OR query, the plain UNION ALL, a shared cash balance, totals read before the migration lock and the balance read before the wallet lock. The OR query passed the first version of the test, so the idle wallet case was added.

The tests in balance_test.go were written together with the migration. Their evidence is the deliberate faults, not a Red run.

## Verification

WSL Ubuntu-24.04, Go 1.27.4, Docker 29.9.2, static Goose v3.30.2 from the local migrate image, Windows Node with Edge.

| Command | Result |
|---|---|
| sh test/money/postgres.sh, sh test/money/http.sh | exit 0, 64 and 62 passes, zero skips |
| sh test/evals/postgres.sh | exit 0, 61, zero skips |
| sh test/auth/postgres.sh, sh test/auth/signup.sh, sh scripts/db001/postgres.sh | exit 0, 17, 13 and 16, zero skips |
| scripts/ops001: all ten suites | exit 0, 46 PASS lines, zero skips |
| sh scripts/check.sh go | exit 0, with the race detector and module boundaries |
| scripts/flow001/browser.sh, test/evals/browser.sh | exit 0, 8 passes |
| Previous Go code (1cd5ccc) on schema 004, test/money/http.sh | exit 0, 56 passes |

Input is the base plus:

- db/004_balances.sql 9b20801d08c39b815144ee0f9fa9da2292538012c404fa94a660d2733abe5e0c
- internal/money/wallet.go 83395f774eec983e6f0adca4009dcff78bb320ff751aec8511a11d2fb09f1244
- cmd/wallet/ready.go 11c7ed21aa9e4f2d2ef0d00992424c9cc05692ab781dd30602e934827eff6093
- scripts/release/restore.sh 2d144e5407b1c2ee9fc46a38590e626a6e0a9d40408304db5d93fdd796fcede2
- test/money/balance_test.go f83ece3ccf84eb4477bee69970ceae47e2dd10699667efacd22ca1572f25e2f5
- test/money/http/cost_test.go 38281451f70f784a14228a5f66aa2a7d58d51d26cdd7a1a5629b8d92023d0934

## Operability

- Failure branches are unchanged: a missing wallet or opening entry logs integrity_error with the request ID and stops writes. A disabled balance trigger fails readiness as schema_incompatible (ready.sh).
- Rows read per request no longer grow with history. The restore check and the migration still read the whole ledger.
- A transfer locks the same two wallet rows in the same order as before, and no longer adds up history while holding them.

## Remaining risk

- No request compares a stored balance with the journal. Only the restore check and tests do. A scheduled reconciliation is still missing.
- 004 has no down migration. Roll back by starting the previous image.
- The migration refuses a ledger in which a wallet is already negative.
- Money code changed, which normally requires an independent review. The candidate waived it, so none was done.
- The evidence of earlier money tasks on the board predates this change. RELEASE-001 must rerun their cases.
- Not run before this commit: web, api and secrets groups. No web or contract input changed. The secret scan reads commits only.
