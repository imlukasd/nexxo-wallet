<!-- nexxo-fp: 2b843602 -->
# MCP-006 | Store transfer intents that only the wallet can confirm once

Tool: Claude Code
Model: claude-opus-5-6
Task: Let an assistant store a transfer that cannot change. Only the wallet can pay it, with the PIN, at most once and exactly as stored, through the two existing routes.
Files: db/014_intents.sql (new), internal/money/ (intent.go new, batch.go, transfer.go, http.go, fail_test.go), internal/edge/ (approval.go, http.go), cmd/wallet/ (assistant.go, main.go, ready.go), api/openapi.yaml, docs/ (architecture, invariants-and-tests, mcp, product-spec, security), tasks.json, test/agent/ and test/agent/http/ (intents_test.go, settled_test.go new, access_test.go), test/money/ (send_test.go, http/intent_test.go new), migration numbers in the other test launchers, scripts/ops001/ (migrate, privileges, ready), scripts/flow001/browser.sh and this log.
Status: Implemented on branch mcp-006, on top of the tests in 7f686d5. On 2026-12-28 the candidate approved the brief with Q1 to Q5, then the failing tests and their commit, then the test corrections with the fixes B1 and B2, then the last test additions, this commit and the push to main. Deployment is a separate decision.

## Tests that changed after they were locked

Each was shown to the candidate and approved. None expects less.

| File | Why |
|---|---|
| test/money/http/intent_test.go | One statement cannot see a row that its own function has just stored. The key is now read in a second statement |
| test/agent/http/intents_test.go, dismissal | Inside a transaction PostgreSQL keeps showing the first list of sessions. The lock now has a connection of its own |
| test/agent/http/intents_test.go, two tabs | Two wallets in one test wanted the same port and names. Each case is now a subtest |
| test/agent/intents_test.go | TestPREP01State paid without a claim, which the database now refuses. New: a connection that ends while its call waits |
| scripts/ops001/ready.sh | New: each of the two new triggers switched off must stop traffic |

The HTTP tests were red before any code existed, so these three mistakes only showed against the implementation. settled_test.go in both folders holds the cases of the review.

## Independent review

A fresh wallet-reviewer wrote 32 expectations from the specification before it saw the change, then read the diff, then the results, then the fixes. It ran nothing itself. It found no way for the new server to pay twice, pay other lines or say "dismissed" for a paid intent.

| Finding | Severity | Result |
|---|---|---|
| B1: a payment that ran past the time of its intent was reported as expired and then as posted | Medium | Reproduced. The page and the assistant now wait for the lock before they say expired. Tested |
| B2: only the Go code tied a key to its intent. The previous server could pay a closed intent, or other lines | Medium | Reproduced. A trigger on decisions and batches refuses a payment without a claim. The send functions did not change. Tested |
| C1: the two triggers were created in an order that could deadlock with a running batch | Low to medium | Reproduced as 40P01, order changed. Both orders were tried by hand, no test in the repository |
| C2, C3: the assistant could still hear expired without a wait, within microseconds or in another isolation level | Low | One read, and only READ COMMITTED is accepted. The second is tested |
| C4, C5: readiness did not check the triggers, and a missing claim looked like a database fault | Low | Checked and named intent_not_claimed. Tested |
| B3: preparing tells which names exist | Low to medium | No tool calls it yet. The limit is in the acceptance of MCP-008 |
| B4, B5: gaps in the documents | Low | Corrected, or written down as limits in docs/mcp.md |
| The hostile program does not compare balance shards | Low | Not changed. The role has no right on them |

## Results

2026-12-28, Windows 11, installed Chrome, Node on Windows, Go and Docker in WSL, PostgreSQL 18.6 in disposable containers, one laptop, simulated data only. All on the final code unless noted.

| Check | Result |
|---|---|
| The ten database suites | Passed, none skipped. test/agent: 50 pass lines for the database, 38 over HTTP |
| scripts/ops001, 15 scripts | Passed. ready.sh again with its two new cases, 15 passed |
| check.sh go with the race detector, api | Passed. The api check ran before the last edits, which did not touch the contract |
| Real server and Chrome | flow001 8 and test/evals 4 checks passed |
| check.sh web | Types, lint, 74 unit tests, build and 115 browser tests passed. web/ did not change |
| Previous server (5728812) on schema 14 | test/money/http: 29 passed. /mcp answers 503, as written in docs/architecture.md |
| Restore | pg_dump and pg_restore with waiting, paid and dismissed intents: same states and content, both triggers enabled |
| PostgreSQL log | None of the ten private values of TestPREP03Logs. Other suites were not searched |
| gitleaks | No leaks in the files. The history is scanned after the commit and before the push |
| CI, deployment | NOT RUN |

**Planted faults**, each alone in a throwaway copy: 20, all caught by the test meant for them, while the unchanged copies passed. Among them: granting app.send, dismissing in one statement or without the lock, checking the time before the ledger or from the start of the transaction, no claim, a claim in its own transaction, no comparison of the content, no wait, and each trigger missing.

**Problems on the way.** Two planted faults survived at first. One was planted wrongly, on the old app.send with four arguments. The other showed a missing test, which is there now. stop.sh failed once, 503 instead of 201, while faults, browser and all scripts ran together. It then passed 7 of 7 times here and on main, and in every later run. It holds a lock for 1.8 s against a limit of 2 s, so load is the likely cause, but that is not proven. Docker stopped once when drive C was full. The suites it cut off were repeated.

## Operability

- **Logs.** A closed intent (intent_closed), a payment without a claim (intent_not_claimed), a write stop and a storage failure write one line with route, status and request ID. Proved by TestPREP03Closed, TestPREP03Logs and TestFailClassification. Answers 400, 404 and 409 write nothing, as on the other routes.
- **Growth.** With 50,000 old intents of one user, on an earlier build of 014 without the triggers: the list 0.6 ms, preparing 58 buffers, the claim of an ordinary payment 6 buffers. Indexes on (owner, key) and (owner, expires_at) bound them. Intents are never deleted. The trigger costs about 0.2 to 0.4 ms for each send, measured roughly.
- **Locks.** A payment holds its intent until it commits, about three seconds at most, then wallets, then shards. Dismissing takes only the intent, preparing only the user row. Migration 014 holds up signups, password changes and payments until it commits.

## Limits

- The previous image closes /mcp on schema 14. The wallet keeps working.
- No tool prepares intents before MCP-008, and no page shows them before MCP-007.
- While a payment runs past the time of its intent, the assistant can prepare the same transfer again. Paying that one needs the PIN again.
- The PIN is checked before the intent, so a wrong PIN costs a try on a closed intent.
