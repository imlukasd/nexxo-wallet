<!-- nexxo-fp: d0909973 -->
# MCP-003 | Connect an AI assistant that can read the wallet and nothing else

Tool: Claude Code
Model: claude-opus-5-6
Task: Let a user connect Claude to the wallet with a token, so that it answers balance, history and totals in the chat and can never send money.
Files: db/013_agent_access.sql, internal/agent/ (new), internal/auth/ (agent.go new, account.go, http.go, pin.go, service.go), internal/edge/http.go, cmd/wallet/ (assistant.go new, main.go, main_test.go, ready.go), web/ (Assistant.tsx new, Panels.tsx, WalletScreen.tsx, App.tsx, contract.ts, http.ts, dialog.css, agent-review.spec.ts new), scripts/release/, scripts/ops001/ready.sh and tls.sh, test/agent/http/ (review_test.go new, fixture_test.go, tools_test.go), compose.yaml, api/openapi.yaml, go.mod, go.sum, README.md, docs/ and this log.
Status: Implemented on branch mcp-003, on top of the tests in a065bc7. On 2026-12-28 the candidate approved the brief with Q1 to Q6, then the failing tests and their commit, then four corrections of test files, listed below. Commit, merge, push and deployment are separate decisions.

## Tests that changed after they were locked

Each was shown to the candidate and approved before the edit. None expects less.

| File | Why |
|---|---|
| test/agent/http/tools_test.go | It renamed a database function and then expected 401 for a wrong token. By then the role check had closed /mcp with 503, as intended. The wrong token is now tried first |
| scripts/ops001/ready.sh | My new case needed an eleventh signup in a minute. The limit is ten, so the app restarts before the last one |
| scripts/ops001/tls.sh | Live mode refuses the published demo password of the assistant. The script now makes its own |
| test/agent/http/fixture_test.go | The log line is written before the answer but reaches the test through a pipe. 2 of 18 runs failed under load. It now waits up to 2 s for the same line |

cmd/wallet/main_test.go passes one more argument, because a function got a parameter. Its expectation is the same. New files hold the cases of the review: test/agent/http/review_test.go, internal/agent/days_test.go, internal/agent/guard_test.go and web/tests/browser/agent-review.spec.ts.

## Independent review

A fresh wallet-reviewer wrote 74 expectations from the specification before it saw the change, then read the diff, then the results. It ran nothing itself. It found no way to move money, read another wallet or use a dead token.

| Finding | Severity | Result |
|---|---|---|
| Several calls in one request passed the limit of 60 a minute, with older protocol versions | Medium | Reproduced (200 with two results), refused and logged, tested |
| **In that fix:** 65,536 spaces in front of the list hid it, and the body limit doubled | Medium | Reproduced, fixed with one limit over the whole body, tested |
| The page could deny a connection that exists, after a 503 | Medium | Reproduced, fixed, tested |
| CET, EET, MET and WET: Go uses summer time and PostgreSQL does not, so a payment moved to another month | Medium | Reproduced, only UTC and names with a region are accepted, tested |
| A corrected test no longer looked for a rejected token in the log, and another never reached the error text of a tool | Medium to low | Both covered by a new test |
| Migration 013 could deadlock with a transfer | Low | Seen once in one run with 20 senders, none in one run with the lock taken first |
| Loading the list extended the session | Low | Fixed, tested |
| A day without midnight began an hour early | Low | Fixed, tested |
| The role check missed CREATEDB, REPLICATION and schema public | Low | Extended. No test for these three |
| No balance should be told if the opening entry is missing | Low | Not changed. Reading the ledger there broke a locked test, which wants a balance while the ledger is locked. The wallet and the ledger check still find it |
| Gaps in the documents | Low | Fixed |

After the rechecks it reported no open critical, high or medium finding.

## Results

2026-12-28, Windows 11, installed Chrome, Node on Windows, Go and Docker in WSL, PostgreSQL 18.6 in disposable containers, one laptop, simulated data only.

| Check | Result |
|---|---|
| test/agent: database 12 tests, HTTP 18 tests | Passed |
| The other 8 database suites | Passed, none skipped |
| scripts/ops001, 15 scripts | Passed. agent, ready, tls and restore again after the last fix |
| go vet, race tests of cmd, internal, scripts, test | Passed. The database suites skip here, so /mcp was not run under the race detector |
| Browser | 115 passed. Web unit tests, types, lint and build passed |
| Real server and Chrome | flow001 8 and test/evals 4 checks passed |
| check.sh api, go mod verify | Passed. Only modules were added, no version changed |
| gitleaks | No leaks in 114 commits and in the uncommitted files |
| Upgrade | A database made by 805de85 with 600,000 entries, then the new bootstrap, 013 (1.4 s) and app. A summary of all of it took 1.2 s, a page about 10 ms |
| Previous image on schema 13 | Sign-up, PIN, a send, a batch and balances work |
| Claude Code 2.1.358 | Nine questions in Vietnamese, equal to SQL over the ledger. Asked to send money, it said that it cannot. Two of them again after the last fix |
| CI, Claude on the web, another browser, a screen reader | NOT RUN |

Browser, flows, upgrade and the other database suites ran before the last change, which touches only how /mcp reads a request body, tests and documents.

**Planted faults**, each in a throwaway copy: 10 in the migration, 19 in Go. All were caught except one that only changes the level of a log line. The brief required four: granting app.send, months in UTC, no owner check and no expiry check. Each failed the assertion meant for it.

**Problems on the way.** The panic guard had no test until a planted fault survived. One carried-over fault was not faulty any more, because my script put the missing index back. Corrected, it is caught. Two web builds at once are refused by the build lock.

## Operability

- **Logs.** Refusals and failures of /mcp write one line with the request ID and cause: origin_rejected, token_rejected, rate limit, batch_rejected, protocol_rejected, invalid_argument, timeout, integrity_error, agent_store_error, agent_role_unsafe, panic. Proved by Doors, Limit, Logs, InnerErrors, SlowSummary, UnsafeRole, Batch and TestGuardSurvivesPanic. Successful questions write nothing.
- **Growth.** A page reads at most 21 rows per side from an index: 13 to 48 buffers over 60,000 entries. A summary grows with its period, so it is limited to 366 days and 3 s and gives no partial total. Three new indexes on posted entries replace one, so every transfer updates two more.
- **Locks.** Reading takes no row lock. The last use of a token locks its own row at most once a minute. Creating a token locks the user row for one short statement, after the password was hashed. The assistant has its own pool of four connections.

## Limits

- 013 blocks transfers, sign-ups and wallet reads while it builds its indexes.
- The provider of the assistant receives balances, names and amounts. A handle is text that a stranger chose.
- One user with very slow questions can hold all four connections. That blocks other assistants, never the wallet. Requests with a wrong token have no limit of their own.
- Go and the database image carry their own time zone data and could differ after an update of only one.
- If a user's wallet row were missing, get_balance refuses, but lists and totals answer empty.
- If the session check fails while a new token is on the screen, the panel closes and the token is lost. The user ends it and creates another.
