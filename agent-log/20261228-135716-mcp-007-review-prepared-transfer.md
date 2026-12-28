<!-- nexxo-fp: d3925e1c -->
# MCP-007 | Review and confirm a prepared transfer in the wallet

Tool: Claude Code
Model: claude-opus-5-6
Task: Let the user open what an assistant prepared, from a link or from "Waiting for you", check it and pay it with the PIN or decline it. Page only: no change to the server, API, database or dependencies.
Files: web/src/features/transfer/ (Prepared.tsx new, session.ts, Batch.tsx, Status.tsx), web/src/features/wallet/WalletScreen.tsx, web/src/api/contract.ts, web/src/styles/shell.css, web/tests/ (prepared.test.mts and browser/prepared.spec.ts new, browser/fixture.ts), scripts/flow001/ (prepared.mjs new, browser.sh), docs/ (invariants-and-tests, mcp, product-spec), web/README.md, tasks.json and this log.
Status: Implemented on branch mcp-007, on top of the tests in 1915b97. On 2026-12-28 the candidate approved the brief (no edit button), then the failing tests and their commit, then the test changes below and this local commit. Not pushed, not deployed, CI not run.

## Decisions

- An intent is paid with its stored key and lines, or declined. A change is a new request in the chat.
- Its pending record is version 3 and names the intent, for one person as well. The page of 4a6b88a was tried with such a record: it blocks, sends nothing and keeps the record.
- After a missing receipt the page reads GET /v1/intent without a PIN. Only dismissed, expired or intent_closed ends the attempt.
- The own list of the user is never read, replaced or removed by a prepared transfer.

## Tests that changed after they were locked

Shown to the candidate and approved. None expects less.

| File | Why |
|---|---|
| scripts/flow001/prepared.mjs, query | A list keeps its key in app.batches and its lines have random keys. The query counted two foreign keys for a correct payment. A page that really used another key still fails it: 3 payments, 2 of them foreign |
| prepared.mjs, sign-up | test/evals/browser.sh runs the same launcher, and the 11th sign-up in a minute got 429. It now waits as told and tries once more |
| prepared.mjs, one more wait | The boxes were read before the review was shown |
| web/tests/browser/prepared.spec.ts | 12 tests added at the end for the findings below. The 21 before them did not change |

prepared.mjs could not run past its first steps before a page existed, so its mistakes showed only against the implementation.

## Independent review

A fresh wallet-reviewer wrote 41 expectations from the specification, then read the diff, then the fixes and results. It ran nothing. It found no way to pay twice, under a wrong key or with a damaged list, and no open finding of medium or higher severity at the end. The last four small fixes were made after its final report and were not reviewed again.

| Finding | Severity | Result |
|---|---|---|
| The query in prepared.mjs miscounts lists | High, test only | Confirmed by the run, corrected |
| The list said "Nothing is paid yet" about a payment with a lost reply | Medium to high | Fixed: the list claims nothing, and leaves out what this tab is paying. Tested |
| The review started from an older list, so the tick for a recent payment could be missing | Medium | Fixed: no payment before a fresh answer, and again after a return to the tab. Tested |
| A link was lost when the session ended or the page was reloaded while it waited | Medium | Fixed: the fragment stays until the server answered or the user closes it. Tested |
| "Load older" discarded the answer about waiting transfers | Low to medium | Fixed. Tested |
| Too little money ends an intent for good without a warning | Low | Warning before the PIN. With a hidden balance it always shows, so it gives nothing away. Tested |
| A list that could not be stored was replaced after a prepared payment, also after a blocked one | Low | Fixed. Tested |
| Closing the dialog while declining hides a failure | Low | Not changed. The transfer stays in the list |

The reviewer first doubted that "expired" from GET /v1/intent is final. It checked the server and withdrew that. TestPREP03ExpiresDuringPayment covers it and was not run again here, because the server did not change.

## Results

2026-12-28, Windows 11, installed Chrome, Node on Windows, Go and Docker in WSL, disposable PostgreSQL container, one laptop, simulated data only. All on the final code and the committed tests.

| Check | Result |
|---|---|
| Red on 1915b97 | PREP-04: 21 failed, 3 passed. PREP-05: 21 of 21 failed. PREP-06 stopped at the missing page |
| Types, lint, build | Passed |
| Unit tests | 98 passed, none skipped |
| Browser tests | 148 passed, none skipped or repeated. 33 of them are PREP-05 |
| scripts/flow001/browser.sh | 9 passed. PREP-06: balances 820000 / 1150000 / 1030000, no payment under another key |
| test/evals/browser.sh | 5 passed |
| Look | Desktop, 320px with a name of 40 letters, and the dark theme, by eye. No screen reader was used |
| Go, database and ops suites, api, secrets, CI | NOT RUN |

The three PREP-04 tests that passed before the page existed hold rules that the old code already kept: two tabs with a list share its key, intent_closed means nothing for an ordinary payment, and another user can do nothing.

**Planted faults**, each alone in a throwaway copy: 14, all caught. The eight from docs/mcp.md, and: a result that touches the draft, another intent accepted as the answer, ticks not needed, a link that replaces an open payment, a blocked payment that forgets the list, paying while the transfer is read again. The link fault was caught by a click that timed out, not by its own message. Of the 12 added tests, 7 were also run against the page before the review and failed there.

**Problem on the way.** Two builds that start together are refused by the lock of Vite. Such runs now start 20 seconds apart.

## Operability

- **Logs.** No server path changed. The page logs nothing and shows no key.
- **Growth.** At most five waiting transfers and 20 lines. One request for the list with each load of the balance, one for the state when a review opens and when the user returns. Nothing runs on a timer.
- **Locks.** None added. Reading a transfer that ran out of time can wait for a payment that is still running, about three seconds at most.

## Limits

- A payment from another device while this window stays in front is not noticed, so the ten-minute tick can be missing. Asking on a timer would keep the session alive.
- In a blocked tab a link waits until the tab is resolved. The page says so.
- The two tests with two tabs accept either order of events, and the output does not say which one happened.
- No tool prepares transfers before MCP-008, so the README does not mention this yet.
- The database of browser.sh lives for 300 seconds, and a sign-up can now wait up to a minute. The runs took less than two minutes.
