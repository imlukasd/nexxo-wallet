<!-- nexxo-fp: 6df0eabb -->
# MCP-008 | Prepare a transfer from the chat and report its result

Tool: Claude Code
Model: claude-opus-5-6
Task: Let an assistant find the person, store one transfer or a list for the user to confirm, show it on a card and report the state from the ledger. It can never move money.
Files: db/015_agent_recipients.sql (new), internal/agent/ (prepare.go and card.html new, http.go, tools.go), internal/edge/ (guard.go, quota_test.go new), cmd/wallet/ (assistant.go, main.go, ready.go), test/agent/, scripts/flow001/ (assistant.mjs new, browser.sh, prepared.mjs), scripts/ops001/ (migrate.sh, ready.sh), the migration number in the other suites, README.md, docs/ (architecture, invariants-and-tests, local-development, mcp, product-spec, security), tasks.json and this log.
Status: Implemented on branch mcp-008, on top of the tests in 4507996. On 2026-12-28 the candidate approved the brief, with scripts/ in scope and without the field `warnings`, then the failing tests and their commit. The candidate then approved the test changes below, this commit, the new text on the page as a commit of its own, and the push to main. Not deployed.

## Decisions

- 60 names a minute and user over both tools and all tokens. A list costs its number of lines, before anybody is looked up. A limit on calls would allow 1,200 names.
- Part of a name finds only people this user has paid. Whoever only sent money is not suggested. A stranger who signed up under the short name comes last.
- The state is asked for by `intentId` only and comes from the ledger. `prepare_transfer` never returns the key.
- The link is built from the configured origin, never from the request.
- The card is one static page without any address. It asks the wallet through the host and says "Paid" only after `posted`. "No money has moved" carries the time at which it was true.
- The same lines in another order are another transfer.

## Tests that changed after they were locked

None expects less.

| File | Why |
|---|---|
| test/agent/recipients_test.go, a name | The fixture expected `an_` not to find `lan_anh`, which contains it. Now `lananh`, which a wildcard would find by mistake |
| recipients_test.go, the bound | 150 buffers instead of 400. Measured: 66, and 1,098 with a plain DISTINCT |
| test/agent/http/prepare_test.go, logs | Renaming the function closed `/mcp` before the tool ran, so the test proved nothing about the tool. The function now fails inside |
| prepare_test.go, two matches | Added: a stranger with the short name comes last |
| test/agent/http/names_test.go | Added: a refused repeat does not deny what an earlier call stored |
| test/agent/http/tools_test.go | One comment |
| scripts/flow001/assistant.mjs | Added: the time in the sentence, the wait for an answer, the state of another transfer, a message from another frame, a second result |
| internal/edge/quota_test.go | New: calls that arrive together |

## Independent review

A fresh wallet-reviewer wrote 43 expectations from the specification, then read the diff, then the fixes and results. It ran nothing. While writing the expectations it had also seen the list of planned faults in docs/mcp.md, and said so. It found no way for an assistant to move money, read another wallet, learn a key or avoid the limit on names.

| Finding | Severity | Result |
|---|---|---|
| The card kept saying "No money has moved" after a payment elsewhere, and while it asked again | Medium | Fixed and tested |
| After a lost answer, a repeat refused by the limit or a stop said "Nothing was prepared" | Medium | Fixed and tested |
| The page where a token is created says that an assistant reads. It does not mention preparing | Medium for a release | Outside the brief. The candidate then approved it, and it follows as a commit of its own |
| A signup under a short name got the first place in the search | Low to medium | Fixed and tested |
| Three texts promised more than the server enforces, two others were stale or contradicted each other | Low | Fixed |
| The log test did not reach the tool | Low | Fixed |
| The first fix let a card keep "Paid" beside the result of another transfer | Low | Fixed and tested |
| The test for a message from another frame could pass with a broken card | Low | Fixed, fault planted |

The last two fixes were made after its final report, as it had asked, and were not reviewed again.

## Results

2026-12-28, Windows 11, installed Chrome, Node on Windows, Go and Docker in WSL, disposable PostgreSQL containers, one laptop, simulated data only.

| Check | Result |
|---|---|
| Red on 4507996 | PREP-07 failed on the missing function, PREP-08 on unknown tools, PREP-09 at its first call |
| check.sh go, with -race | Passed: 58, only the opt-in measurement skipped |
| check.sh db | 10 suites passed, nothing skipped: 16, 17, 22, 53, 51, 61, 65, 100, 29 and 78 tests |
| check.sh ops | 15 scripts passed |
| check.sh browser | 10 and 6 passed. PREP-09: 670000 / 1250000 / 1080000, no payment under another key |
| Previous server on schema 015 | 13 of 13 PREP-03 tests passed, so prepared transfers can still be paid and declined. /mcp answers 503 |
| Look of the card | 360 px, light and dark, by eye. No screen reader was used |
| Secrets | The 123 commits before this one are clean. To be repeated after the commit |
| Web and API groups | NOT RUN, web/ and api/ did not change |
| CI, the card in Claude or another real host | NOT RUN |

After the last two card fixes, the browser and Go groups, test/agent/http.sh and scripts/ops001/agent.sh ran again and passed. The other suites ran just before. They do not use the card.

**Planted faults**, each alone in a throwaway copy, all caught: 16 in the server and database, 11 in the card. The 16 ran before the fixes from the review, except the one without a mutex. All eight from docs/mcp.md are among them. The fault that logs the query was first planted in the request ID, which the test ignores, and passed. Planted as the outcome, it was caught.

**Trial with Claude Code**, usefulness only, on a disposable wallet:

| Phrase | What happened |
|---|---|
| "Gửi 100k cho Bình" | One transfer of 100,000 to binh, with the link, and "not sent yet" |
| "Chuyển cho An 50 nghìn", with an_nguyen and an_tran | Asked which one. Nothing stored |
| Owing two friends 100k each, in a confusing sentence | One list of two, and a note that the sentence contradicts itself |
| "1tr2 cho binh" | Nothing stored. Explained the balance and the limit |

One run of each. No payment was made.

## Operability

- **Logs.** Every refusal writes one line with the request ID and its cause, without names, amounts, intent IDs or tokens. TestPREP08Refusals, TestPREP08LostAnswer and TestPREP08Logs check it.
- **Growth.** The search follows the number of people paid, not payments. Growth with very many people was not measured, and the statement ends after three seconds with an error. The limiter holds 10,000 users.
- **Locks.** The search takes no row lock and migration 015 changes no table. Preparing and asking for the state lock as in MCP-006.

## Limits

- The default policy of a real host for inline scripts was not verified. If it forbids them, the card stays empty and the text of the answer still says everything.
- The limiter lives in memory: one instance, a fixed window with up to 120 names across a boundary, and empty after a restart.
- Storing a transfer while WALLET_WRITES=stopped is known from reading the code, not from a test.
- The server cannot force an assistant to ask which An is meant. The review in the wallet and the PIN are the protection.
- Tokens that already exist can prepare transfers after this release.
