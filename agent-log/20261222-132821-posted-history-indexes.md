<!-- nexxo-fp: eba67b9f -->
# Money | Keep denied transfers out of the history indexes

Tool: Claude Code
Model: claude-opus-5-6
Task: Fix two faults that an independent review found in c76ce67 (stored balances, migration 004).
Files: db/005_posted_history.sql, test/money/http/cost_test.go, the migration version in scripts/flow001/browser.sh, scripts/ops001/{migrate,ready}.sh, test/auth/signup.sh, test/auth/signup/fixture_test.go, test/evals/postgres.sh, test/money/http.sh and test/money/http/fixture_test.go, docs/{architecture,local-development}.md and this log.
Checks: Red without 005, then every Go, database, container and browser group exited 0. CI has not run on this change.

## Decision

On 2026-12-22 the candidate allowed an independent review of c76ce67. The candidate merged it as ec15b8d before the findings were fixed, saw both reproductions and the proposed SQL, and asked for a small direct fix without a brief or a reconciliation script. No board change.

## Findings

The read-only wallet-reviewer froze 18 expectations from the specification, then read the diff. Main reproduced both high findings in disposable copies.

1. **Denied transfers slowed down history.** They are stored but never shown, yet the history indexes held them. Anyone can address them to a wallet. With 6,000 of them a wallet with one entry read at least 6,004 ledger rows, and with 300,000 it read 300,004 in 31 ms at most. The cost test missed this because it inserted posted rows only.
2. **Repairing a lost opening entry credited it twice.** Deleting an entry leaves the stored balance alone, inserting it again adds to it. The wallet then stored 2,000,000 against a ledger of 1,000,000 and could send 1,000,000 twice. Only the database owner can cause this, but the local guide led there.

The review also found that the guide still promised to detect negative ledgers and did not say that a migration blocks writes. It assessed no test results, and nobody has independently reviewed this fix.

## Change

- 005 replaces both history indexes with indexes of posted rows. The query is unchanged.
- The cost test adds 6,000 denied transfers from Alice to Chi in every case.
- The guide says which faults requests find and gives the statement that recomputes balances after a repair.
- ready.sh now removes every version from 4 on, because removing 4 alone leaves 5 as the newest. Readiness still requires 4: without 005 history is slower, not wrong.

## Verification

WSL Ubuntu-24.04, Go 1.27.4, Docker 29.9.2, static Goose v3.30.2, Windows Node with Edge, simulated VND. Input is ec15b8d plus this change, including:

- db/005_posted_history.sql aed7c754edaa4800208ad1f1350edc126b4decf88a8c33dc47a98c23343f35e3
- test/money/http/cost_test.go a87eeb78ae9f439e52f9b0fdd2751ab82a97c4681845f46178e57adb6d3043ac

| Check | Result |
|---|---|
| New cost test with 005 emptied | exit 1 as intended, 6,002 to 6,043 rows where at most 200 are allowed |
| sh scripts/check.sh go | exit 0, with the race detector |
| sh scripts/check.sh db | exit 0, 6 suites, 233 passes, zero skips |
| sh scripts/check.sh ops | exit 0, 10 suites, 46 passes, zero skips |
| sh scripts/check.sh browser | exit 0, 8 passes |
| Go code of c76ce67 on schema 5, test/money/http.sh | exit 0, 62 passes |
| Lost opening entry, inserted again, then the documented statement | stored and ledger 1,000,000, second send refused |
| Building both indexes on 2,000,000 posted rows | 2.9 s |

Web, api and secrets groups were not rerun: no web or contract input changed, and the secret scan reads commits only.

## Operability

- No server code changed, so failure logging is unchanged.
- Rows read per wallet request no longer grow with posted or denied history. Denied rows still take storage, up to 20 a minute per user.
- 005 blocks transfers and signups while it builds the indexes.

## Remaining risk

- Drift between stored balances and the ledger is still found only by tests and the restore check. The repair depends on someone following the guide.
- 005 is forward only. Roll back by starting the previous image.
- The merge commits 593bece and ec15b8d were made on GitHub without an Agent trailer.
