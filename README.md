<!-- nexxo-fp: e6b5c71c -->
# Wallet · Demo VND

A small wallet: sign up, receive 1,000,000 simulated VND, send money to another user and see both histories. Every movement is a double entry in PostgreSQL. No real money is involved.

**Status.** It is live at [nexxo-wallet-production.up.railway.app](https://nexxo-wallet-production.up.railway.app), on a free plan with simulated money. It also runs locally with one command.

[License: MIT](LICENSE.md) · [API contract](api/openapi.yaml) · [Architecture](docs/architecture.md) · [Security model](docs/security.md) · [Agent logs](agent-log/)

## Run locally

You need Docker Compose and a free port 8080.

```bash
docker compose up --build
```

Open `http://localhost:8080`. The command starts PostgreSQL, applies the migrations once and only then starts the app. `docker compose down` keeps the data. Adding `-v` deletes it.

## Try it in two minutes

1. Sign up as two users in separate browser profiles. Each starts with 1,000,000 VND.
2. Send 120,000 VND from the first to the second. The first transfer asks you to choose a six-digit PIN with your password. Review the recipient and amount, enter the PIN and confirm.
3. Refresh the second profile. Expect 880,000 and 1,120,000 VND, with the same transfer ID in both histories.
4. Sign out and back in. Restart with `docker compose down` and `up`. The balances stay.

After 15 seconds the page offers a short film about the AI assistant, once per browser. Close it and you are back where you were.

## What I chose to build

A wallet, because it shows the hard part of a payment system in a small space: money must move exactly once, even when requests race or replies get lost.

- **In scope:** signup, sign-in, password change, transfer PIN, balance, transfers from 10,000 to 1,000,000 VND, payments to several people with one PIN, receipts, paged history with a date filter, the balance at the end of any hour, day or month, recovery after a lost reply and [an AI assistant that reads and prepares transfers](#ask-an-ai-assistant).
- **Left out:** top-ups, withdrawals, fees, currencies, reversals, email and recovery of a forgotten password. Simulated funds are enough to test every rule about moving money.
- **Stack:** Go and PostgreSQL behind a React and TypeScript page, served from one image and one origin.

**A design I rejected: check the balance in the API before calling the database.** Alice has 1,000,000 and sends 600,000. The money moves but the reply is lost, so her browser asks again with the same key. An early check now sees 400,000 and answers "insufficient funds" for a transfer that succeeded. She may then pay a second time. The database therefore looks up the key first and checks funds second, under the wallet lock. I would add an early check only as a hint in the page, never as the decision.

## Where money can change

| Path | Code |
|---|---|
| Opening credit | Trigger on every new user in [002_money.sql](db/002_money.sql) |
| Transfer | Function `app.send`, current version in [011_busy_wallets.sql](db/011_busy_wallets.sql) |
| Request handling | [internal/money](internal/money) |

- **Two legs.** Each posted entry debits one account and credits another by the same whole number of VND. No floating point is used.
- **One writer.** The app logs in as a role that can run `app.send` and read views. It cannot write to the ledger or to balances directly.
- **Who gets it.** Before paying, the page asks whether the recipient exists, since when, and whether you have paid them before. This catches a handle nobody has. It cannot catch a typing error that is someone else's handle.
- **Who pays.** The sender always comes from the session, never from the request body.
- **Who approves.** Every new transfer needs the sender's [PIN](#how-a-transfer-is-approved). The key is looked up first, so repeating a finished transfer returns its receipt without a PIN.
- **Races.** `app.send` locks what it changes in a fixed order, always including the sender's wallet, then reads the balance. Of two 600,000 sends from 1,000,000, one is posted and one is denied.
- **Retries.** Each transfer has a key. The same key always returns the first result, including a denial, even after a restart. Keys never expire.
- **Lost replies.** The page keeps the pending transfer and looks up its receipt. It never sends again by itself. This works within the same tab. Closing the tab loses the pending transfer. The browser asks first, but check the history before paying again.
- **Lists of people.** The key of a list is chosen when it is started, so a duplicated tab asks for the same payment. A refused list comes back with its bad lines marked and a new key. While a result is unknown, the list cannot be edited. [Details](docs/extensions.md#web-004--the-page-for-several-people).
- **Stored balances.** A trigger moves each wallet's balance with every entry. The ledger remains the source of truth.

## Ask an AI assistant

A user can connect Claude, or another assistant that supports MCP, and ask in the chat: "How much did I send to bao last month?" The answer comes from three tools: balance, transfers and totals. "Send 100k to bao" finds the person, stores the transfer and gives a link. The user checks it in the wallet and types the PIN there. [How to connect](docs/local-development.md#connect-an-ai-assistant).

- **It cannot pay.** `/mcp` uses its own database login, which can run seven functions: five that read, one that stores a transfer to confirm and one that reads its state. None of them moves money. No prompt or tool description is counted as protection.
- **It reads one wallet.** Claude and Claude Code sign in: the wallet opens a page, asks for the password and lets the user allow reading alone or preparing as well. Other assistants use a token made in the wallet. A connection ends after 30 days, on request, or with a password change. The session cookie does not work on `/mcp`, and no token works on the rest of the API.
- **The server adds up, not the model.** Totals are computed in the database. A summary that takes too long gives an error, never part of a total.
- **It can be wrong about what it prepared.** The wallet shows the stored people and amounts, not the words of the chat. The result comes from the ledger. A user who confirms without reading can still be misled.
- **Collecting names is slow, not impossible.** It may try 60 handles a minute, counted in lists as well. Part of a name finds only people the user has paid.
- **What it costs:** the company that runs the assistant receives the balance, names and amounts. The page says so before anything is connected.

## How sign-in works

A handle and a password, so the demo needs no email or third party.

- **Passwords:** 15 to 128 characters, hashed with Argon2id (19 MiB, 2 passes, 1 lane) and a random 16-byte salt.
- **Sessions:** a random 32-byte token in an HttpOnly, SameSite=Lax cookie. The database stores only its SHA-256. It ends after 15 minutes without use or 12 hours in total, changes on every sign-in and stops working after logout. The page warns about a minute before an unused session ends, and never extends it on its own.
- **Lost device:** changing the password signs out every other device. "Sign out on all devices" ends every session. A sign-in with the old password that is still running at that moment gets no valid session.
- **Live mode:** requires HTTPS, a Secure `__Host-` cookie and a verified database certificate. The app refuses to start otherwise.
- **Forged requests:** every POST needs the exact origin and a custom header.
- **Guessing:** limits per network and per handle, and one error message for a wrong password or an unknown user. Guesses at the password change count too.
- **Names:** new users cannot take handles such as `support` or `nexxo_help`. Lookalike spellings and words outside the [list](internal/auth/reserved.go) are not caught.
- **Secrets:** they come from the environment. The passwords in `compose.yaml` are public demo values, and live mode refuses the app's demo password.

### How a transfer is approved

An open session shows who signed in, not who is paying now. So each new transfer also needs a six-digit PIN, chosen with the password before the first one.

- **Five wrong tries in a row lock it.** Only a new PIN, set with the password, ends the lock. Waiting or restarting the server does not.
- **A try is counted before the PIN is compared**, in the database, so parallel guesses cannot pass the limit. A correct PIN gives the tries back.
- **The PIN that was checked must still be the current one** when `app.send` holds the wallet locks. Otherwise nothing is stored.
- **What it does not stop:** someone who knows the password can set a new PIN. Each correct PIN of the owner allows up to four more guesses. Someone at an open session can lock the PIN. A copied database would reveal the PINs, because six digits are quick to try.
- **The database trusts the app** to compare the PIN. A compromised server could claim that it did.

Trade-offs: a PIN is not a second factor, since the password can replace it, and a forgotten password cannot be recovered. Signup, transfers and the recipient check reveal whether a handle exists. The check is limited to 30 a minute per user, and an assistant can try 60 more. The app role can read password hashes, which it needs for sign-in. Next I would add passkeys, recovery, a check against leaked passwords and a narrower way to read hashes.

## Evidence

The [release log](agent-log/20261222-133839-release-001.md) maps all 17 pre-release cases to tests and lists every result on `350cec2`. The [review of 29 December](agent-log/20261229-130740-review-minimum-against-transfer-rules.md) repeats every group on the current server code, except the API contract check, which CI runs. The page changed after it: one log covers [saved transfers](agent-log/20261229-131850-free-tab-below-minimum.md), another [the film](agent-log/20261229-153852-assistant-film-offer.md). The [last live log](agent-log/20261229-161538-release-002-film-live.md) says what was checked on the public link and what was not.

| Question | Test | Observed | Limitation |
|---|---|---|---|
| Would we notice swapped recipients when all balances still match? | `TestIntentControls`, `TestIndependentIntent` | The comparison rejects the swap | The faulty result is synthetic |
| Can two 600,000 sends spend 1,000,000 twice? | `DB02_wait_COMMIT`, `DB02_wait_ROLLBACK` | The second waits. It is denied after a commit and posted after a rollback | One database server |
| Can two equal transfers hide a swapped receipt? | `equal_instructions` | Two IDs, each tied to its own key | A comparison outside the app |
| What if the reply or the COMMIT answer is lost? | `TestCommitRecovery`, `test/evals/browser.sh` | One transfer, same receipt | Local fault injection |
| Can another user read or spend as me? | `TestIdentityIsolation` | Refused, no money moved | Local only |
| Can someone with my open session guess my PIN? | `TestPIN02ParallelGuesses`, `TestPIN02Lock` | Of 20 parallel guesses, five are compared. The lock survives a restart | The password can replace the PIN |
| Does a long history slow a wallet down? | `TestHistoryIndependentCost` | At most 44 ledger rows read after 6,000 entries and 6,000 denials | Counts rows, not time |

Run them with `sh scripts/check.sh go|db|ops|web|browser|api|secrets` on Linux or WSL. The [local guide](docs/local-development.md#checks) lists what each group needs. A database, container or browser suite that skips a test counts as failed. [CI](.github/workflows/ci.yml) runs the same groups.

## How I directed the agents

Codex CLI with GPT-6 built the foundation, ledger, sign-in, page and first evaluations. Claude Code with Claude Opus 5.5 and 5.6 did the abuse limits, isolation checks, containers, CI, stored balances, the PIN, payments to several people, the AI assistant, the current interface and the releases. Every task has a log in [agent-log](agent-log/), and [tasks.json](tasks.json) tracks the plan.

- **Time:** the brief suggests 3 to 4 hours of intensive work within one week. I took about two weeks, because I wanted to understand every place where money can go wrong and to read how payment companies handle it.
- **Preparation:** the design documents and API contract were written with AI help before the first commit. The Git history covers 16 to 29 December 2026.
- **Parallel work:** sign-in and the page were built at the same time on 16 December, in separate worktrees from one base commit, then merged through pull requests. The money tasks ran one after another, because they share a schema. Running more agents at once also used up my quota quickly, so most later work went one task at a time.
- **Tests first:** for most features the failing tests were committed before the code. Commits marked "Lock" or "Red" show this.
- **Independent checks:** the evaluations derive their expectations from the specification and keep their own record of what should happen. Reviewers wrote down expectations before they saw the code.
- **A gap:** three merge commits made on GitHub (593bece, ec15b8d and ecb14f5) lack the `Agent` line. I left the history as it is.

### Where I stepped in

- **The history query was correct but slow.** The agent's first version of `readWallet` found a wallet's entries with `debit = me OR credit = me`. I asked for measurements before changing it: with a million entries, the first page took up to 730 ms. I looked for a better approach and chose `UNION ALL`, so each side reads its own index and stops after one page. The first page now takes 0.4 to 3.4 ms. A plain `UNION ALL` still read too much for idle wallets. A test that counts rows caught that, and the query was corrected. [Log](agent-log/20261222-125205-stored-balance-history-reads.md)
- **All tests were green, but the change was wrong.** Balances had been stored to make long histories fast, and every suite passed. I had an independent agent review it. It found that refused transfers, which anyone can address to you, still slowed your history down. A wallet with one entry read at least 6,004 rows after 6,000 refusals. After the fix it reads 2. The test had only ever inserted successful transfers, so it now includes refused ones. [Log](agent-log/20261222-132821-posted-history-indexes.md)
- **I asked for evidence before approving the tests.** For CI and restore, I asked the agent to back four behaviours with documentation. Two changed. CI no longer cancels runs on main, so no commit there goes unchecked. A restored wallet now starts with writes stopped, so the ledger can be compared first. [Log](agent-log/20261222-094127-ops-001-wave-c.md)
- **Failures left no trace.** An isolation check showed that three causes of a 403 looked the same and logged nothing. I asked for that fix, then extended it to the silent 429, 500 and 503 errors and asked for JSON logs. Each now records its cause and a request ID, never the raw error text. [Log](agent-log/20261222-043958-rejection-logs.md)

## Two bottlenecks, measured

Everyone who pays the same wallet, such as a shop, waits for its lock. Before changing that, I measured whether it is what slows the app down. Transfers per second on one laptop:

| 64 people paying at once | All to one wallet | Each to their own |
|---|---|---|
| Ledger step only, without the PIN check | 396 | 4,740 |
| Whole request, as the app runs today | 67 | 68 |

1. **Checking the PIN comes first.** Two password or PIN hashes run at once, and the others wait up to a second, then get 429. This hides the lock completely. More servers solve it, because hashes are independent, once the request limits no longer live in one process.
2. **The lock of a busy wallet comes next.** More servers make it worse, because they all wait for the same row. By these numbers it would show at about six servers paying one wallet.

**Decision:** the owner can split the balance of a busy wallet into 64 parts, so that payers on different parts do not wait for each other, while payments from it stay strictly checked. The part is random, so two payers can still meet. In a later measurement of the final code, with 64 people paying, the ledger step rose from 519 to 3,450 transfers per second. **No wallet on the live link is marked.** It does not make today's single server faster, and the [plan](docs/extensions.md#money-007--busy-wallet-with-sharded-credits) says so. It also covers the alternatives and the deadlocks the prototype exposed.

## Limits and next steps

- **Reconciliation runs outside requests.** A [command](docs/local-development.md#when-writes-stop) compares every wallet with the ledger and stops writes on a mismatch. It took about 7 s for 2 million entries. On the live host it runs by hand: the free plan has no scheduled jobs, and nothing sends an alert. A payment rewritten consistently in every table needs a record outside this database.
- **One instance.** Request limits live in memory, so a restart clears them and a second instance would double them. Behind a proxy they follow the client address the proxy reports, which was [measured on the chosen host](docs/local-development.md#live-settings) before release.
- **A batch is all or nobody.** One line that cannot be paid refuses all of them, and one slow wallet holds up the others for up to 2.5 s. That fits up to 20 people inside this wallet, not a payroll or another bank. The [plan](docs/extensions.md#money-009--pay-several-people-with-one-confirmation) says when to change it.
- **Refused transfers are stored.** They no longer slow reads but use space, up to 20 a minute per user.
- **Rolling back to the image before the PIN blocks transfers** for everyone who has set one. They get an error and no money moves. Users without a PIN can send without one there. The rest of the wallet works.
- **Migrations 004, 005, 008 and 013 block transfers while they run.** 004 and 005 took 0.8 s and 2.9 s on about 2 million entries. 008 took 1.7 s. 007 briefly blocks sign-in too. 013 also blocks wallet reads and was not measured at that size. A live system would need an online migration.
- **One currency, two legs.** Fees, splits or exchange rates need a richer journal.
- **Not production ready.** A regulated product also needs identity checks, an audit trail, backups with point-in-time recovery, alerting and a way to reverse payments.
