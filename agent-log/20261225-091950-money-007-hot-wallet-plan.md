<!-- nexxo-fp: bdc43f00 -->
# MONEY-007 | Measured bottlenecks and a plan for a busy wallet

Tool: Claude Code
Model: claude-opus-5-6
Task: Measure what limits payments to one busy wallet, then check, correct and complete the sharding plan so that another session can build it.
Files: docs/extensions.md, docs/invariants-and-tests.md, docs/roadmap.md, README.md, tasks.json and this log.
Status: Plan only, on branch money-007 from e57304dab9c46b62b701d79251f9fcefb894930f, uncommitted when this log was written. No application code, migration, contract or test changed.

The candidate asked for the measurements on 2026-12-25. The agent advised against building shards, because hashing hides the lock on one server. The candidate saw the numbers and decided to build them anyway, to study the problem without the submission deadline, and to show both bottlenecks. The decisions D1 to D9 and all later approvals are still open.

## Measurements

One laptop (i5-12500H), Docker 29.9.2, PostgreSQL 18.6 with fsync and synchronous_commit on, disposable databases without a network, simulated VND. Application code of e57304d. Each value is the median of three runs of 1.3 to 2.5 s after a warm-up. The migration image was byte-identical to db/ and scripts/release/. The scripts are not in the repository.

| Run | How | Result per second, at 4, 16 and 64 payers |
|---|---|---|
| Ledger step | The real `attempt` in internal/money over a Unix socket | One wallet 583, 514, 396. A wallet each 1,604, 3,850, 4,740 |
| The same with a delay | At least 1 ms added before every message to the database | One wallet 175, 184, 108. A wallet each 390, 1,665, 3,996 |
| Whole request | The real server over HTTP with sessions and PINs, 2,000 payers | One wallet 70, 67, 67. A wallet each 68, 69, 68 |
| Whole request, 16 hashes at once | The same with one changed number in a copy | One wallet 100, 144, 145. A wallet each 101, 143, 148 |
| Hashing alone | Two at once | 77 |

At 64 payers 56 to 59 connections waited for a row lock on average when all paid one wallet, and none otherwise. The ledger runs had no error. Of 3,739 requests in the first HTTP run six got 429 and moved nothing. After every run the ledger check was clean and the credits of the busy wallet matched its entries.

## Prototype

The planned migration was written once outside the repository, SHA-256 starting a3fca073c74336fc, to test the design and not as code to copy.

| Question | Observation |
|---|---|
| Is money ever wrong during a load? | 5 s each of a mixed load, two busy wallets paying each other, and a busy and an ordinary one: no error, and every one of 1,677 snapshots held the exact total |
| Does FOR UPDATE deadlock? | Yes: 1 posted, 91 times 40P01 in 5 s |
| Do two busy wallets deadlock if each locks only its own shards? | Not in 5 s of random load. In a forced order twice out of two. With one ordered lock never |
| Does the current ledger check accept shards? | No. It reported a fault and stopped writes on correct data. The adapted check was clean |
| Speed, one run at 4, 16 and 64 payers | Ordinary wallet 635, 566, 355. 16 shards 1,583, 3,475, 3,692. 64 shards 1,589, 3,596, 4,707. A wallet each 1,675, 3,732, 5,018 |

## Corrected in the earlier plan

- It locked the payer's shards and left the credit to the trigger. Two busy wallets can then deadlock.
- It gave FOR NO KEY UPDATE as a matter of speed. It is needed for correctness.
- It expected the older image to show too little money. The view hides the change from the application. The older ledger check is the danger.
- It did not mention the repair guide, which would count shard money twice, nor refusals, which should lock no shard.

## Failures on the way

The first container run stopped, because the test binary was not executable. One script inserted an empty section into the plan, which was noticed in the diff and repaired.

## Limits

- Server, database and load shared one laptop. The live host was not measured.
- The cause of the limit at 16 hashes, processor and memory, is inferred. Processor use was not recorded.
- The number of servers that would fill one wallet is a division of two measurements, not a test with several servers.
- The prototype was not reviewed, and it did not cover repeated keys, restore, a changed mark or the older application image. The plan lists these as tests.
- Of the outside sources only the Modern Treasury, Oracle and PostgreSQL pages linked in the plan were read.

Checked: the board validator accepts the tasks, fingerprints match, links resolve and `git diff --check` is clean. It first needed 26 as an accepted number of cases, in the preparation workspace.
