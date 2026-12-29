<!-- nexxo-fp: 2ce60c8d -->
# Invariants and independent evaluations

**Test specification.** This file defines what to check. Results are in the [README](../README.md) and the [task logs](../agent-log/). Freeze expectations before reviewing the implementation. Record command, environment, UTC, exact SHA, exit code, counts and a redacted artifact. Use disposable databases, synthetic data and independent cookie jars. No load tests or fault injection on the live URL.


## Verification record

The 44 distinct case IDs in this catalogue define the expected set. The [task board](../tasks.json) assigns each case to its primary verification task. Supporting lanes supply evidence as needed. Each ID includes its named subcases and edge cases. The evaluator maps runner output to those cases and compares the expected set with the actual results on the same revision. Count distinct IDs separately from subcases. A repeated pass cannot cover a missing case.

| Status | Evidence required |
|---|---|
| PASS | All required observations for the case were exercised and matched. Required negative controls failed at the intended assertion. |
| FAIL | An observation contradicted the expected state. Preserve the smallest reproducer and the failing revision. |
| BLOCKED | A prerequisite failed or the experiment could not establish its preconditions. Record the reason, such as a missing blocker observation. |
| NOT RUN | No completed execution evidence, including skipped, filtered or undiscovered checks. Record what remains. |

For each case link the existing log or CI artifact with the revision, command, environment, UTC, fixture or random seed, expected and actual observations, exit status and redacted evidence. Identify the failing layer, such as environment, fixture, specification, evaluator or application. Re-run affected cases after a fix and retain the earlier result. A case with any required branch blocked or unrun cannot pass.

### What would fool the check?

| Claim | Weak evidence | Independent observation |
|---|---|---|
| A retry moved money once | Two HTTP responses contain the same ID. | Compare the submitted actor and key with the raw decision count, the exact two legs, both complete histories and final balances. |
| Two withdrawals competed | One response succeeded and another failed. | Observe the second database connection blocked by the first, then check the different outcomes after commit and rollback. A rate limit cannot demonstrate serialization. |
| A timeout recovered safely | A client hid a successful HTTP response. | Verify the HTTP path and both commit-boundary branches separately. After settlement inspect the primary before a retry and again after recovery. |
| Access was denied | An invalid write returned any error. | Prove that the tested action is valid in a disposable control, then isolate the privilege check under the runtime role. |
| The UI shows the correct user | The latest response includes the expected actor. | Delay an older request across an identity change and a same-user refresh. Verify the visible screen, pending intent and durable state. |
| The evaluator detects a regression | The negative run exited with an error. | First pass a known-good fixture. Require the intended assertion to fail on a single fault. Restore the original and rerun the same command. |

**Worked review example.** With two equal payments under different keys, fabricate a receipt with the second key and the first decision ID. The UI may know only the submitted fields. The independent evaluator must reject the wrong ID using the stored mapping. A comparison based solely on echoed request fields must fail this control.

## Guarantees to falsify

| Rule | Prevention | Detection and independent evidence |
|---|---|---|
| Exactly one opening credit per successful signup | Unique wallet and seed, atomic provisioning | SIGN-01 and missing-seed reconciliation |
| Each posted send matches its confirmed intent | Actor from session, recipient resolved once, paired entry | INTENT-01 against inputs saved outside the application |
| No overdraft | Ordered wallet locks and fresh funds read | RACE-01, RACE-02 and prefix sums |
| Same actor and key yield one decision | Unique decision, no expiry, compare typed fields | ID-01 through ID-04 and UX-01 |
| No other money writes | Restricted writer, no direct runtime mutation | DB-01, DB-02 and permission inspection |
| A new transfer needs the current PIN, and at most five wrong ones in a row are compared | Version compared under the wallet lock, try counted before the comparison | PIN-01, PIN-02 |
| One list of people is paid once and never shown as paid or failed without its stored result | Key minted with the draft, one pending slot, every line compared with the answer | BATCH-03 |
| An AI assistant reads one wallet and can neither move money nor reach another one | Own database role without any table right, functions that take the token digest, own door without cookies | AGENT-01, AGENT-02, AGENT-03 |
| What an assistant prepared is paid at most once, as stored, and only by the wallet | Claim and payment in one transaction under the lock of the intent, a trigger that refuses a payment without the claim, state computed from the ledger | PREP-01, PREP-02, PREP-03 |
| The page pays a prepared transfer only under its own key, and says that nothing was paid only when nothing can be paid any more | The pending record names the transfer, its state is read from the server after a receipt is missing | PREP-04, PREP-05, PREP-06 |
| An assistant can try only a limited number of names, and its tools report no payment that the ledger does not have | One budget of names for both tools, state read from the ledger | PREP-07, PREP-08, PREP-09 |
| An assistant that signs in gets only what the user allowed, and nothing brings an ended connection back | Single-use code bound to its verifier, client and address, one row per connection under its lock, refusal of preparing in the database | OAUTH-01, OAUTH-02, OAUTH-03 |
| History and session isolation | Recheck session, expected actor, owner-scoped SQL | AUTH-01 through AUTH-03, UX-02 |

## INTENT-01 · Correct totals can still hide a misdirected transfer

Use canonical handles such as alice, binh, chi and dung for A through D and UUIDv4 keys for K1 and K2. Independent inputs are A → B and C → D for 120000 each, distinct keys, four opening balances of 1000000. Before the implementation runs, store the expected sender, key, receiver and integer amount outside the application. Join the observed result by actor and key, then use that receipt ID to compare both history sides and the exact debit and credit accounts. Expect each transfer to appear only for its actual participants. Check the original receipt again after replay.

Feed a synthetic result with recipients swapped to the same comparator. All four balances still match. Require a failure specifically on recipient binding. Also try changing one amount and adding an extra pair. The correct fixture must pass. Keep this test independent of the mapping used by the writer. A public HTTP test can check history. A separate DB test with an authorized read connection checks postings. Do not add admin endpoints.

**Exact comparison** — Capture immutable instructions before execution. Compare expected and observed multisets in both directions, including multiplicity of (actor, key, receiver, VND, amount, outcome). Count one decision per distinct admitted intent, zero new decisions for replay, mismatch and admission errors. Check persisted and returned actorId and key. Bind each first decision ID to one actor/key and require stable IDs across HTTP retries, SQL, receipt reads and all history pages. For each posted send expect exactly one corresponding item per participant and two matching legs. A denial has a receipt and zero legs or history. Include missing, duplicate, extra denial, extra round trip, swapped sender, swapped target and swapped amounts as negative controls.

**Identical instructions** — A pays B twice for 120000 under distinct K1 and K2. Expect balances 760000 and 1240000, two sends and two distinct IDs. Substitute K1's receipt for K2, then repeat with a falsely echoed K2. The UI must catch the first case. The independent database and ID comparison must catch both. Do not infer the true key from the request alone. For unconstrained concurrent schedules accept all valid serial outcomes, or force the order with a barrier.

## Two demonstrations worth showing first

### RACE-01 · Can two different intents spend the same funds?

Fresh actors alice, binh and chi, each with 1,000,000. Use three independent PostgreSQL connections, not goroutines sharing one transaction. Use the real runtime role for writers.

| Step | Connection 1 | Connection 2 | Observer |
|---|---|---|---|
| 1 | BEGIN, send alice → binh 600000 with K1, keep posted result uncommitted | Record backend PID, wait for signal | Verify initial state |
| 2 | Hold transaction | BEGIN, asynchronously send alice → chi 600000 with K2 | Poll pg_blocking_pids(pid2) with a short deadline until it contains pid1 |
| 3 | COMMIT after observation | Must resume with insufficient_funds and commit denied decision | Read a fresh snapshot after both transactions finish |
| 4 | Repeat on a fresh fixture, ROLLBACK at step 3 | Must succeed this time | Verify no trace of the rolled-back K1 |

First schedule expected balances 400000 / 1600000 / 1000000, one posted send, one denial, two legs for the send. Second schedule 400000 / 1000000 / 1600000. Use explicit signals, bounded polling and cancellation cleanup. A missing blocking observation is inconclusive or failing. Never interpret a timeout or two HTTP 429s as evidence. Pool size must accommodate all three connections. Keep test lock deadlines above the bounded observation window.

### ID-01 · Did the network failure lose the transfer?

Intercept the first response on a local test client after upstream commit. Verify it is a 201 in the harness, then withhold it from the UI. Reload the same open tab. Check that receipt lookup retrieves that decision. Separately resend identical key and fields through HTTP, including a fresh login. Expect 201 with the same id and fields, exactly one send in each history and balances 880000 / 1120000. Count DB rows independently where permitted. A matching status alone proves little.

**Separate commit uncertainty check** — In a disposable environment disconnect the app from PostgreSQL around COMMIT. Exercise two controlled branches. Withhold the acknowledgement after the server commits, then in a separate run prevent COMMIT from reaching the server and ensure rollback. Confirm each branch through an independent primary connection after settlement. Require no false definitive failure or duplicate, and identical-key recovery to one posting. If the boundary cannot be controlled mark this test unrun. Test cancellation while blocked and verify locks release and pool capacity recovers. Dropping HTTP alone covers only ID-01’s browser path.

## Acceptance catalogue

| ID | Procedure | Must observe |
|---|---|---|
| SIGN-01 | Race two signups for the same canonical handle. Separately force transaction rollback after the trigger | One 201 and one 409, one user, one account, one seed, one fresh session. Rolled-back fixture has none |
| DB-01 | With runtime credentials try direct inserts, updates, deletes, truncate and view writes on ledger objects. Inspect grants including PUBLIC. With owner in rolled-back fixtures try malformed shapes | Runtime write privileges denied. Zero, negative, missing required fields, cash as sender of send, same wallet and second seed rejected |
| DB-02 | Run each check listed under Independent checks below on a clean fixture and on disposable bad fixtures, including a missing seed. Compare to the external oracle | No violations on clean data. Named invariant catches each deliberately inconsistent fixture. Do not alter shared data |
| RACE-02 | Concurrent K1 and K1, same actor and identical body on two connections, repeat with edited second amount. Then A→B and B→A with distinct keys | One decision for K1, identical ids or one mismatch. Both opposite sends settle without lost money. Bound retries and capture SQLSTATE |
| ID-02 | Replay K with amount or recipient edited. Then use K on a different actor. Send identical original body with a genuinely new key | 409 without write. Different actor's scope independent. New key creates another valid transfer if funded |
| ID-03 | Restart app against same data. In a separate disposable fixture insert a decision dated 25 h earlier during owner setup. Restart, then replay that fixture key | Same outcome and id, no extra entry. Also verify migrations and scheduled jobs contain no key expiry |
| ID-04 | Deny 600000 after spending 600000. Receive 300000. Replay denied K. Try a new K. Repeat missing-recipient scenario after registration | Old denial persists, new intent can succeed, missing-recipient denial remains stable |
| API-01 | Try numeric JSON, 0, 01, 1.2, -1, whitespace, exponent, max+1, huge strings, duplicate fields or headers, trailing bytes, unknown sender, missing K, oversized request | No decision or balance change. Verify 400/413/415 as applicable. Test valid 1 and 1000000 with fresh fixtures |
| API-02 | Generate 22 movements locally below limiter or via runtime DB. Paginate. Add another movement between page reads | No duplicate or omitted original ids, no denial history, exclusive cursor. A fresh first page includes the new entry |
| AUTH-01 | Wrong password, missing user, repeated passwords for different users, expired token, fixed-cookie login, logout then replay original cookie | Generic login errors, distinct salted digests, fresh session, expired and revoked tokens fail. Inspect live cookie flags |
| AUTH-02 | Missing or foreign Origin on each POST, missing custom header, wrong content type, burst bad logins, review captured logs | Deny as specified. Bounded 429 with Retry-After. No secret or body in logs |
| AUTH-03 | A pays B. Use unrelated C with A's key and C's own header. Try forged sender. Switch cookie to B while confirming A's draft | C sees unresolved and only own history. Reject unknown sender with 400 and stale actor with 403. No extra send |
| AUTH-04 | Leave a session unused for 15 minutes while asking /v1/me. Use one that is over a minute old. Touch it again after it ended. Use a second tab before and after the warning. Leave the page open and untouched past the end | Only real use extends it, never past 12 hours, and nothing revives it. The page warns only when no tab was used |
| AUTH-05 | Change the password with a wrong, equal or short one. Finish an old-password sign-in after the change, once with its insert already running and once before it starts. Run two changes at once. Spend the guess limit from another network, then act as the owner | One change wins, every earlier session fails and the slow sign-in gets no valid session. The owner is not locked out |
| SEND-01 | Look up an unknown, new, paid and damaged recipient. Fail and delay the lookup. Repeat it past the limit | Unknown blocks before any send, first transfer is stated, failure only warns. The limit is apart from sends |
| PIN-01 | Send without a PIN set, then with it missing, wrong and right. Repeat a decided key without it and while locked. Replace the PIN between its check and the send. Call the older send function | A new transfer needs the current PIN. Refusals store no decision and move nothing. A decided key returns its receipt. No ledger alarm |
| PIN-02 | Guess in parallel past five tries. Restart while locked. Finish a correct try after later wrong ones. Leave during a correct try. Set and replace with a wrong password or an ended session. Capture logs and browser storage | At most five guesses in a row are compared. The lock survives a restart and ends only with the password. A lost connection costs no try after a correct PIN, and still counts a wrong one. No PIN or hash appears anywhere |
| HOT-01 | Pay one busy wallet from many payers at once. Spend money that is only in its shards, twice at once and before a credit commits. Refuse while a shard is locked. Repeat a key after the wallet was marked | Exact totals, one decision per key. Payers on different shards do not wait. The shards count as funds only once committed, and a refusal locks none |
| HOT-02 | Force two busy wallets to pay each other, and a busy and an ordinary one. Read balances during the load. Change one shard by hand. Repair, back up and restore with money in shards. Act as the runtime role. Page while credits commit out of order | No deadlock in a single attempt. Every snapshot holds all money. The ledger check finds the changed shard. The runtime cannot touch shards. No entry repeats or is lost |
| BATCH-01 | Pay three people different amounts with one key and PIN. Try a total above the balance whose lines all fit, bad lines, changed lines and a key that was used for a transfer. Compare a batch of one with a transfer | Each person gets exactly the written amount or nobody gets anything. All bad lines are named. A refusal is final for its key. One key pays once. Same decision as a transfer |
| BATCH-02 | Force batches with opposite recipients, also busy ones, and a transfer against a batch. Stop writes and replace the PIN during both lock waits. Break the connection around COMMIT. Mix the load. Plant a batch that disagrees with its payments. Back up and restore | No deadlock in a single attempt. No snapshot shows half a batch. Nothing or everything after a lost connection. The ledger check stops writes. The hold covers batches |
| BATCH-03 | Compose, review and send a batch on the page. Correct one line after a refusal. Reload a draft. Lose the reply, reload, use a second tab, switch the user, answer with another list | Other lines survive the refusal and the reload. The corrected list has a new key. An unknown result locks the list. One batch. The page never calls an unknown result paid or failed, and never resends another list |
| AGENT-01 | Act as the database role behind `/mcp`: read every table, send money, use a dead token or somebody else's page cursor. Compare totals with an independent sum across month borders, time zones and a busy wallet. Page through a long history | Five reading functions, preparing and looking up an intent, and nothing else. A dead token reads nothing. Exact totals, and a page costs the same in a long history |
| AGENT-02 | Connect with a hand-written MCP client and call every tool. Use a cookie, a foreign or own origin, a wrong token and the token on `/v1`. Send wrong arguments, block the database, give the role an extra right, leave out its login, restore a backup | The numbers of the worked example. Each refusal is logged with its request ID and without token, argument or amount. A slow total is refused, never partial. Trouble at this door leaves the wallet working. No token survives a restore |
| AGENT-03 | Create, copy and end a connection on the page. Lose the reply. Enter a wrong password. Use 320px | The page first says what the assistant sees. The token is shown once and kept nowhere. A lost reply is not called a failure |
| PREP-01 | Prepare intents as the role behind `/mcp`: valid, repeated, with bad lines, a sixth one, two at once. Call every function in random order with valid and dead tokens. Pay, refuse, dismiss and expire some, then ask for their state | Stored exactly as asked and never with its key in an answer. At most five wait. The state follows the ledger. No balance and no ledger row changes |
| PREP-02 | Claim an intent with other content, after its time, during a dismissal and while it expires. Dismiss it during a payment. Let its time end during a payment. Confirm it twice at once. Pay without a claim, as the previous server would. Cut the connection before the commit | One clear result: paid once, or never. Dismissed or expired is only said when no money moved or will move. Without a claim nothing is paid. A paid intent keeps its receipt after its time |
| PREP-03 | Confirm for one person and for several over HTTP with the PIN. Use another user, the other route, changed lines, two tabs, a write stop and a lost commit. Capture the logs | The two existing routes pay exactly the stored lines. A closed intent answers `intent_closed` and is logged. No line of the log holds a key, a name or an amount |
| PREP-04 | Run the payment logic of the page with a prepared transfer while the user has a list of their own. Refuse the PIN, refuse it for good, close it, lose the reply and reload. Answer the question about its state with every state, an error and another transfer | Always the stored key and the right route. The own list keeps every byte. Only a closed state of this very transfer ends an unknown attempt, without a PIN |
| PREP-05 | Open a prepared transfer on the page from its link, also before signing in, and from the list. Enter a wrong PIN, decline, pay it in another tab, let it end, lock the PIN. Let the list go out of date, end the session under a link, refuse to store the user's list. Use another user's link, a damaged one, one during an open payment, a keyboard and 320px | Who prepared it, every line and the total before the PIN. One payment under one key. A first and a recent payment need a tick. A foreign link shows nothing. The page never asks for the list by itself |
| PREP-06 | Prepare as the assistant's role on the real server and database, then pay in the browser: a link, a wrong PIN, a lost 201, two tabs, an end after a lost request, a refusal by the user | Exact balances and rows, and no payment outside the keys of the prepared transfers |
| PREP-07 | As the role behind `/mcp`, look for people by part of a name and by the whole name: paid before, refused, only received from, a stranger, the user. Use an underscore, a wildcard, a dead token and a history of 60,000 payments | Part of a name finds only people this user has paid. Anybody else needs the whole name. The work follows the number of people, not of payments |
| PREP-08 | Prepare over MCP, pay in the wallet and ask for the state, for one person and a list. Try two matches, a PIN field, bad lines, 61 names over both tools, a lost answer, somebody else's transfer, a write stop and a hostile program with random calls. Read the logs and the card | The state comes from the ledger. A repeated call returns the open transfer. Refusals store nothing and are logged without names, amounts or IDs. No tool changes a balance |
| PREP-09 | Show the card in a page that plays the host, on the real server. Pay from its link, let the host lie about the input and the result, cut the connection, come back, decline | Exact balances and no payment under another key. The card says paid only after the wallet said so, and never "no money has moved" without an answer. It asks for nothing on a timer |
| OAUTH-01 | Act as the two database roles: use a code twice, late, with another verifier, client or address, or after a password change. Renew with the current, the previous and older tokens. End the connection in every way. Prepare without the right. Run two calls at once for a code, a renewal, an ending and the last of five places | One connection per code, and none for a wrong one. A lost answer can be repeated, any other reuse ends the connection for everybody. No renewal moves the end or revives anything. AG004 without the right |
| OAUTH-02 | Sign in over HTTP by hand and with the client of the official SDK, knowing only `/mcp`. Try 23 addresses that are almost right, broken requests, a foreign origin, a wrong password. Refuse each part of a trade. Take tokens to a second server on the same database. Block the database under 40 renewals. Read the logs and restore a backup | No answer goes to an unknown address. Each refusal has the code of the standard and its cause in the log. Trouble is never `invalid_grant`, and the wallet answers meanwhile. No secret in the log. Nothing survives a restore, and another server knows no token |
| OAUTH-03 | Open the page of the consent signed in and signed out, allow, refuse, mistype, lose the reply, use a keyboard and 320px. Then the whole path in a browser on the real server with a listener on a local port | The page names the client, the address and the rights. Preparing starts unticked. An unknown client leads nowhere. Neither password nor code stays in the browser. Disconnecting stops the assistant |
| UX-01 | Double click, lose response, reload, 404 while first transaction in flight, then check again. Disable storage in separate run | Single original K, no automatic resubmit, visible uncertainty, safe same-key retry. Storage failure blocks send |
| UX-02 | While pending, expire session then login as C. Return as A. Delay a previous fetch. Test small viewport and keyboard | No cross-actor data or resend. A can recover. Stale response ignored. Labels, focus, errors and direction accessible |
| UX-03 | Use every group of the account by keyboard and at 320px. Count drawn frames at rest, behind a dialog, with reduced motion and without WebGL. Watch every figure while the balance changes. Finish a transfer as recorded, declined and expired. Measure text contrast on every cover | Actions are grouped and signing out comes last. Motion rests within five seconds and the wallet works without it. No figure appears that the wallet never had, and none while it is hidden. Only a recorded transfer is celebrated. Text stays readable |
| SHIP-01 | Fresh clone, one-command startup and restart. Live test with two new profiles. Check the deployed revision and public license | Same flow works locally and over HTTPS, balances persist, public repo visible signed out |
| LOG-01 | Run history check on full clone. Compare tasks, prompts, parallel timestamps, agent logs, actual diff and README | No stale paths, missing logs or trailers. Disclose gaps in provenance and any manual fixes |

**Independent oracle** — Evals should derive expectations from [product specification](product-spec.md) and [OpenAPI contract](../api/openapi.yaml) before opening implementation files. The development workspace includes optional examples in `tests/fixtures/transfer-scenarios.json`. Build owned fixtures in test/evals. Extend with fresh cases and a fixed random seed. A tiny dictionary of integer balances and immutable (actor,key) decisions suffices. After every step compare HTTP output and histories to the oracle. Include the seed and minimal failing sequence in reports. HTTP evals cannot prove DB privileges or lock waits.

**Writer negative control** — Locally remove only the writer's amount comparison on a replay. ID-02 must now fail the specific expected 409 assertion. A build failure or a mutation in the UI proves nothing here. Restore the writer, rerun and record both outcomes. Separately test the grader on synthetic incorrect receipts. Preserve the grader revision and initial expectations independently.

## Edge cases for the named checks

| ID | Extra evidence |
|---|---|
| DB-01 | For otherwise valid writes to tables or updatable views, use fresh fixtures and require SQLSTATE 42501. A UNION ALL view may reject a write because it is structurally read-only. In that case verify effective privileges separately and require no change to underlying rows. Inspect PUBLIC, inherited roles, object owners, CREATE, TRUNCATE, sequences, function execution, table and view grants. A constraint rejection is insufficient. Use owner fixtures separately to challenge each null branch. |
| DB-02 | Opening-only 1000000, after sending 120000 expect 880000, after sending 880000 expect 0. Missing wallet or missing seed must stop writes. Verify two-way differences against raw decisions. |
| ID-04 | Hold an overlapping signup during missing-recipient observation. Allow signup to commit afterwards. The same key must keep its denial and a new key can succeed. Preserve the event timeline since current users cannot prove that prior absence. |
| API-01 | Wrong origin plus expired session gives 403. Expired plus bad JSON gives 401. Missing actor gives 400, valid foreign actor 403. Existing K plus "01" gives 400, plus valid changed amount 409. Throttled replay returns 429 and cannot create or resolve a decision. Compare rows before and after. |
| API-01 | Exercise exact key case, escaped duplicate names, invalid UTF-8 and lone surrogate escapes, nulls, second objects, repeated cookies and headers. Valid JSON padded with spaces to 8192 bytes can pass. At 8193 expect 413 even when streamed. Test at service and through ingress. Record upstream rejections separately. |
| API-02 | Exercise 0 synthetic, then 1, 19, 20, 21, 40 and 41 posted items including opening. Check full original ID list, order and final null. Reject foreign, denied, malformed, unknown and repeated cursors with 400. Check cache size and order across two DB sessions. |
| UX-01 | Also drop a 422, remount twice, simulate read, write and clear failures, retry after a provisional 404 and receive a mismatched key. Verify no fresh key on recovery. |
| UX-02 | Force A → C → A, two out-of-order wallet reads for A, a late 404 after a 201 and logout from a stale tab. Test cookie replacement, focus restoration and logout failure. |
| LOG-01 | Check each shipped ref and reconcile one real log per completed task. Record the selected revision, schema digest, fixture version and retest results. |

Keep all mandatory cases visible. Prioritize the grader control, INTENT-01, DB privileges, RACE-01, recovery, auth boundaries and end-to-end signup first. Track unrun cases explicitly. A partial run cannot pass the full gate.

**Release blockers** — Any known double movement, negative balance, unauthorized access, leaked secret, misleading success, broken signup, missing provenance, absent live URL or failing clean start blocks submission. Test gaps require honest reporting. The JD does not prescribe these test names or exact thresholds.

## Independent checks

Run offline with an authorized read-only connection, one consistent snapshot and no public API. A failure blocks release. Investigate the first offending ID without dumping credentials.

- Exactly one cash row. FULL OUTER JOIN users and noncash accounts by ID, fail for any missing side. For each wallet require exactly one posted seed with amount 1000000.
- Per posted id, require exactly two view rows, one debit and one credit, matching raw account IDs and amount. No denied id may appear. Check both directions for missing or extra rows, including zero-row results.
- Join posted sends to their recipients by handle. Verify debit matches the expected actor in external test inputs. Group sends by debit and k, require count = 1. Verify all denials by the external oracle, including replays.
- Recompute per-wallet signed movements directly from decisions, excluding denials. Use ordered window SUM by seq per wallet with ROWS UNBOUNDED PRECEDING. Require every prefix ≥ 0. This order is meaningful per wallet because seq is allocated on insert after locks, accounts only become visible with their seed, and each send has its own transaction. Never interpret seq as global commit order.
- For each wallet require the stored balance, its row in app.accounts plus all its rows in app.balance_shards, to equal its signed movements recomputed from decisions. Demo cash has none. Requests never make this comparison.
- Require total wallet liabilities = cash debits = user count × 1000000 in this sandbox. Compare the external reference example as well. Summing two rows produced by one view is a weak standalone test.
