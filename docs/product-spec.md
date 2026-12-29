<!-- nexxo-fp: 8b6a8b70 -->
# Wallet product specification

## Scope

Build a public signup-to-transfer demo in English for the Nexxo Wallet assignment. Display “Demo VND · no cash value” on all money screens. A user creates a handle and password, receives exactly 1,000,000 simulated VND once, sends to another handle, checks both histories and signs back in. No bank, blockchain, email, real funds, repeat top-ups, cash withdrawals, fees, FX, reversal dashboard, calendar quotas, memo or user directory. Recipient refresh is explicit.

## Behavior to accept

1. A and B sign up in isolated profiles. Each sees one opening credit. Duplicate signup or login creates no additional credit.
2. A reviews the canonical handle and amount before confirming. Show exactly what will be sent. Per transfer allow 10,000 to 1,000,000 VND inclusive, also for every line of a list and for what an assistant prepares. The server enforces the minimum for new payments only: older smaller entries stay in the history, and a key that already has a decision still answers with it. Accept only canonical digits. Reject formatted paste, fractions, whitespace and ambiguous separators. Show formatted VND separately. Never use a floating-point conversion on money.
3. A sends B 120,000. Show the receipt with copyable ID. A sees 880,000 and B sees 1,120,000 after refresh. Each sees the same transfer ID, correct counterparty, amount and opposite direction. An unrelated C gets no private data.
4. History shows posted entries only, newest first. Display seed, in and out explicitly. Fetch 20 at a time, request 21 to determine whether there is another page. Return the last visible posted UUID as next only when a lookahead row exists. Resolve before to a sequence under the same ownership filter. Use strictly smaller sequences. Reject duplicate, malformed, absent-from-history or unrelated cursors with the same 400. An omitted parameter starts page one. New movements appear on refresh. Activity can be limited to a period and to money in or out. The server selects over the whole history, and the page shows the exact totals of the period. Balance replay shows the balance at the end of every hour, day or month and the entries of the chosen one. The page sends moments, so days follow the clock of the device.
5. A denial moves no money. Persist the original denial for a new command passing all admission checks. A different intent can use a fresh key. An uncertain response requires recovery, never a success banner. Logout revokes the current session.
6. Before the review, check that the recipient exists. A missing recipient blocks the transfer. A first transfer to someone and the month their wallet was opened are shown. Hold the transfer while the check runs, for at most three seconds. If it fails, say so and let the user go on, because the transfer resolves the handle again.
7. A session ends after 15 minutes without use. The page asks the server about a minute before, since another tab may be in use, and then offers to stay signed in. Only the user can extend a session: a check by the page must never do it. Changing the password keeps this device signed in and signs out all others.
8. Every new transfer needs the sender's six-digit PIN, whatever the amount. Without one, the review leads to a separate screen that sets it with the password, then returns to the same transfer. Signing in, reading and receiving need no PIN. Five wrong tries in a row lock it until the password sets a new one. The page shows the tries left. A PIN can be replaced in the account panel but not removed.
9. One PIN pays 2 to 20 different people, together at most 1,000,000 VND. Everybody receives the written amount or nobody receives anything. A refusal names every line that can never be paid. Before the PIN the user sees every line in full, the total and the estimated balance left. Names are checked while the list is written: an unknown one stops the review, a failed check only warns. For a first payment the page also shows the month that wallet was opened. If the loaded history shows the same amount to the same person within ten minutes, paying again needs an extra confirmation. There is no such question while the history is loading. If it cannot be loaded, the page says that it could not check.
10. A user can let an AI assistant read this wallet: balance, history and totals. The page says first what the assistant and its provider will see. It needs the password, ends after 30 days or on request, and can never send money.
11. An assistant can prepare a transfer for this user, to one person or up to 20. Preparing moves nothing. Only the owner sees it in the wallet and pays it there with the PIN, once and exactly as prepared, or declines it. It ends after 30 minutes. The wallet lists it under "Waiting for you" and opens it from the link `/#intent=<id>`, also after signing in or a reload, until the server has answered for it. The user sees who prepared it, every line and the total. There is no edit button. A first payment to somebody, and one to anybody paid in the last ten minutes, need a tick. The page reads the transfer from the server before it can be paid, and again when the user returns to the tab. A link of somebody else shows nothing, and no link replaces a payment whose result is unknown. The assistant finds a person by the whole handle, or by a part of it among people this user has paid. A search prepares nothing. If several people match, the assistant is told to ask, but the server cannot enforce that, so the review names everybody again. It reports the state that the wallet recorded. In a chat that can show it, a card lists the people and amounts and says "Paid" only after the wallet said so.
12. Claude and Claude Code can also connect without a token. The user adds the address of the wallet there, and the wallet opens a page that names the assistant, where the answer goes and what it will see. Allowing needs the password. Preparing transfers is a box of its own that starts empty. Refusing needs nothing. An app the wallet does not know is sent nowhere. The account panel shows for each connection whether it only reads. More rights need a new connection.

## Wire contract

Use the [OpenAPI contract](../api/openapi.yaml) for field names, headers, schemas and status codes. Read only the relevant paths and referenced components. All routes share the same origin. GET never moves funds. The server issues a new X-Request-ID for each attempt, outside the receipt. Never reuse a per-attempt ID as an intent key.

| Event | Required interpretation |
|---|---|
| POST 201 or 422 | Final posted or denied decision respectively. Repeat the same actor, key and canonical fields to get the original status and receipt |
| POST 409 key_reused | Same actor and key, valid changed recipient or amount after admission. Keep the original decision intact |
| POST 403 `pin_not_set`, `pin_required`, `pin_incorrect` or `pin_locked` | This attempt stored nothing and moved nothing. It says nothing about an earlier attempt with the same key. A key that was decided before the request arrived gets its receipt instead |
| GET receipt 200 | Inspect outcome to distinguish posted from denied. Verify stored actorId, key, to, amount, currency and any previously known decision ID |
| GET receipt 404 | No visible decision yet. The first transaction may still be in flight |
| Changed cookie | Use session identity, enforce X-Actor-ID. A stale actor must never spend as the new user |

## Admission and recovery

The transfer operation in the [OpenAPI contract](../api/openapi.yaml) defines stage order. Test the first failing stage at the application boundary. Bound actual bytes, including streamed input. Check one exact configured Origin and one X-Wallet-Request equal to 1. Require a single application/json media type, allowing an optional UTF-8 charset. Reject compressed request bodies as unsupported. An invalid or ambiguous session yields 401. A failed session store yields 503. Read actor from session, compare the required actor header to that identity. The throttle counts admitted actor attempts, including retries. Validate one canonical UUIDv4 key and strict JSON before finding an existing decision. No admission error consumes a new key or resolves an earlier uncertain attempt.

For GET wallet and receipt, verify session, then actor syntax and equality before cursor or key validation. The server always scopes receipt lookups by sender. For every sender receipt, fetch actorId and key from the stored decision, never echo input. Only the sender can see these fields. Histories expose no intent key. Reply only after commit. A GET 200 can represent a denial.

## Browser state machine


| Current state | User action or result | Next state |
|---|---|---|
| Edit | Validate digits, preview formatted VND and recipient | Review |
| Review | Confirm once, synchronously lock submit, mint K once and persist {version,actor,key,to,amount} under actor-specific sessionStorage key before POST | Sending |
| Sending | Valid 201 or persisted 422 matching the pending intent | Show posted or declined, clear pending, refetch wallet |
| Sending | First attempt refused for its PIN | Review with the reason, clear pending |
| Sending | Retry of an unknown attempt refused for its PIN | Unknown with the reason, keep the key and ask for the PIN |
| Sending | Timeout, corrupt response, navigation, 5xx or ambiguous retry | Unknown, keep snapshot |
| Unknown | Reload or sign back in as same actor | GET receipt only, never auto-POST |
| Unknown | Receipt found with matching fields | Show original result, refresh activity |
| Unknown, amount below the minimum | 400 for a retry. The server found no decision and makes none for such an amount | Unknown until 60 seconds after the last request that could still be recorded, then rejected and pending cleared. A list becomes a draft again with the same K |
| Unknown | 404 or further uncertainty | Offer “Check again” and “Retry same transfer”. Warn that retry may execute it for the first time |
| Any pending | Session expired or actor changed | Hide private detail, reauthenticate, resolve only for original actor |
| Unknown, prepared transfer | 404 for its receipt | Read `GET /v1/intent`. `dismissed` or `expired` ends the attempt without a PIN, `posted` or `refused` reads the receipt once more. Anything else stays unknown |
| Any pending | 409 key_reused or mismatched receipt | Block resubmission, inspect history and original intent. Never silently generate a replacement |

A list of people uses the same machine and the same pending slot, so a tab has one open payment of either kind. It differs in four points:

| Moment | What happens to the list |
|---|---|
| Writing | Saved after each change as a draft {version,actor,key,lines} under its own actor-specific sessionStorage key. **K is minted with the draft, not at the confirmation**, because a duplicated tab copies the draft and must ask for the same payment |
| Confirm | Written to the pending slot first, then removed from the draft, then sent. From here on it is locked |
| 403 `intent_closed`, also on a retry | Ends the attempt for good. The key belongs to a prepared transfer that was declined or is out of time. Nothing was or will be paid, so the pending slot is cleared |
| Stored refusal (422) | Returned to the draft with every line, the bad ones marked, and a new K. The pending slot is cleared last |
| First attempt refused before it was stored (400, 401, 403, 413, 415, 429) | Returned to the draft with the same K |

A prepared transfer uses the same slot with {version,actor,key,prepared,lines}, for one person as well. Its key and lines come from the server, so it never reads, replaces or removes the draft of this tab, whatever the answer is. After a refused PIN the page returns to the same prepared transfer, never to the ordinary form, which would use another key.

A 201 removes both copies of a list. A 409 or an answer about another list blocks the tab, and the confirmed list stays readable there. Apart from an old list below the minimum, as in the table above, nothing else unlocks a list: a 404 only means that no decision is visible yet. Signing out removes the draft, an ended session keeps it for the same user. A damaged draft is ignored, because nothing in it was sent.

On definite pre-write errors in a first attempt, report and allow correction where safe. A later 401, 403, 400 or 429 does not resolve a prior ambiguous attempt, except the 400 for an amount below the minimum. Block a second draft for this actor in the same tab while unresolved. Refuse to start if storage fails. Validate restored data as untrusted. Clear sensitive displayed state on logout. Never store the PIN. Retain minimal pending fields only for same-tab recovery and disclose shared-device risk. Closing the tab, clearing storage or independent tabs can lose continuity. Warn users to inspect history before a new intent. Different keys can legitimately pay twice. For stronger guarantees add durable server-side drafts tied to the account.

Keyboard-accessible labels, visible focus, human-readable amounts, a distinct pending state and an aria-live status matter. If refresh fails after a posted receipt, display “Transfer recorded. Balance refresh failed.” For a denial, keep the rejection visible and separately report a refresh failure. A stale GET response must not overwrite another actor's screen. Bind each response to a session generation, a request number per resource and an immutable intent when relevant. Invalidate old generations on login, logout or identity transition and old requests on refresh. Terminal results win over late 404s for the same intent. On focus or restoration, hide private UI and revalidate /me before rendering. Attach the original draft actor on send. A different cookie at the server is authoritative.

Logout affects the session represented by the cookie sent, including one replaced from another tab. Warn that tabs share sign-in. Hide state immediately, recheck identity after errors and never claim revocation without confirmation. A failed storage read or initial save blocks sending. If removal fails after settlement, show the known receipt, warn and perform lookup only on recovery. Never auto-repost on remount. An unresolved user may leave to inspect history without starting a replacement transfer.
