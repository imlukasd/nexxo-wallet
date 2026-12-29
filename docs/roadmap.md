<!-- nexxo-fp: affc64aa -->
# Wallet roadmap

Start with [tasks.json](../tasks.json). Find the earliest phase with unfinished work. Pick an available task and predict its outcome before reading the solution. The [implementation plan](implementation-plan.md) assigns files and review responsibilities. The [test catalogue](invariants-and-tests.md) defines the technical evidence.

**A phase passes when all its tasks and all earlier phases are done.** Its last review includes the demonstration and explanation below. Phase numbers describe acceptance milestones. Dependencies control when independent work can begin. An early UI mock can support development while the ledger is being built.

| Phase | Show the reviewer | Explain without reading the code |
|---|---|---|
| 0 · Foundation | Reviewed rules, toolchain, isolated worktrees and a grader that rejects the wrong receipt | Why the right balance can hide a wrong payment |
| 1 · Accounting | A seeded wallet, correct sums, rollback and denied direct writes | Where the two accounting legs come from |
| 2 · First payment | Two real profiles, one receipt and matching histories | How a click becomes a durable decision |
| 3 · Reliability | Two competing writers, stable replays and recovery after a lost acknowledgement | Which outcomes the caller can actually know |
| 4 · Security and UX | Revocation, private reads, delayed responses and keyboard use | Why a stale tab cannot choose the sender |
| 5 · Release | Clean startup, matching live revision and reproducible evidence | A design trade-off, a real failure and a remaining limitation |

## Phase 0 · Foundation and understanding

**Start with SETUP-001.** Compare the original assignment and Copy block with the reviewed inputs. Check the tools and a disposable PostgreSQL instance. Record unavailable prerequisites. Only initialize a submission when the candidate authorizes the build. Freeze interfaces and establish separate worktrees before parallel work.

**Pass when** the candidate can distinguish assignment rules from design choices, the setup is reproducible and the independent evaluator accepts a clean example and rejects both swapped recipients and a false key on the wrong receipt ID. Retain the original predictions. External publication is outside this phase.

## Phase 1 · Database and accounting

Read the [accounting example](architecture.md). Apply 001 and 002 in order. Trace one signup insert, both accounts affected by the opening credit and the postings view. Complete the restricted send writer before sharing 002. Use the application role for normal writes.

**Pass when** a wallet with only its seed shows 1,000,000 VND, sending 120,000 leaves 880,000, spending the rest leaves zero, and a missing seed stops the operation. Show that a rollback leaves no partial opening entry. Prove runtime write restrictions and explain why a failed constraint alone does not prove permission denial.

## Phase 2 · First end-to-end payment

Use the [product specification](product-spec.md) and [API contract](../api/openapi.yaml). Auth and Web can start against frozen interfaces. Integrate signup only on a fresh database with 001 through 003. Enforce session isolation, locking, idempotency and safe recovery from the first real send.

**Pass when** two fresh browser profiles sign up, Alice pays Binh 120,000 VND, and both can sign in again and see 880,000 and 1,120,000 respectively. The same ID appears once per participant with opposite directions. Walk from the session to the transaction, commit, receipt and screen. Trigger a failed signup and check that no credit survives.

## Phase 3 · Financial correctness and recovery

**Predict first.** Alice has 1,000,000 VND. Two distinct requests each try to send 600,000. Write down what the second writer should observe if the first commits and if it rolls back. Locate the lock, the fresh balance query and the commit. Run both schedules on PostgreSQL with an observer.

**Pass when** the second writer sees 400,000 after commit or 1,000,000 after rollback. Only one payment posts in either schedule. Verify stable denial, changed-payload conflict, exact receipt binding, all history pages and independent reconciliation. Exercise HTTP loss and both commit-uncertainty branches separately. A missing blocking observation or uncontrolled fault leaves its case open.

**Apply it elsewhere.** Would adding another Go process change the guarantee? What if the balance query ran in the statement that waited for the lock? Answer with a timeline and a test that could disprove your prediction.

## Phase 4 · Security and user experience

Use the [security model](security.md). Try another user's key, a revoked cookie and a draft opened before a different user signed in. Force two reads to finish in reverse order. Exercise pending recovery with unavailable storage. Check keyboard use and a narrow viewport.

**Pass when** there is no cross-user disclosure or movement, stale responses cannot replace current state and a retry preserves the intent. Show bounded hash work, redacted logs and explicit handling of failed logout. Explain how a session, actor header and intent key serve different purposes.

## Phase 5 · Release and technical defense

Prepare the image and automation in parallel when practical. Rehearse setup from a clean clone and restart without losing data. Check the selected artifact, license, history and test evidence before requesting release authorization. Publication and deployment each require the candidate's permission. AUTH-005 adds a transfer PIN before the final audit. MONEY-007 lets many payers pay one wallet at once and also comes before the final audit. MONEY-009, WEB-004 and MONEY-008 are optional. The [extension plan](extensions.md) describes all three. WEB-005 is optional too. It changes only how the page looks and moves, checked by UX-03. WEB-006 adds motion that shows how a transfer stands and a seal for each receipt, checked by UX-04. MONEY-012 sets a minimum of 10,000 VND and reads the history by time. WEB-008 redraws the scenes and adds activity by date and a clean balance replay, checked by HIST-01, MIN-01 and UX-05.

**Pass when** an authorized live smoke test succeeds, the public revision is accounted for, every case in the catalogue has complete evidence and the candidate can reproduce one negative control and defend one engineering decision. Report actual preparation, learning and build time separately. A local-only build leaves this phase open.

## How to follow progress

Run these read-only commands from the development workspace with Python 3.10 or later. The second command reads a separate submission directory after initialization.

```sh
python -B tests/test_workspace.py --progress
python -B tests/test_workspace.py --progress ../nexxo-wallet-submission
```

The report shows completion by phase, eligible tasks, work in progress, blockers and reviews. It checks the structure of the records. A human still needs to inspect the cited output. A pending task with satisfied dependencies may require separate authorization, especially setup and release.

Before bootstrap, update the workspace board. After bootstrap, update only the submission copy. The integrator records task results from contributors and each candidate review. Progress is derived from the board. Do not maintain a second checklist here.
