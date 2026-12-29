<!-- nexxo-fp: 7a1962a3 -->
# MONEY-012 | free a tab that holds an old small transfer

Tool: Claude Code
Model: claude-opus-5-6
Task: The candidate asked to fix both findings of the log 20261229-130740 and to add a test for the stuck tab. Nothing was committed, pushed or deployed.

Changed:
- `web/src/features/transfer/session.ts`: a retry that gets 400 for an amount below 10,000 VND now ends the attempt, but only 60 seconds after the last request that could still be recorded. Until then the outcome stays unknown and the page says why. A list becomes a draft again with the same key. Prepared transfers are left out, because they expire by themselves.
- `web/src/features/wallet/WalletScreen.tsx`: "Edit transfer" starts with the recipient if the form is empty, as after a reload.
- `docs/invariants-and-tests.md` (API-01 no longer calls 1 VND valid, MIN-01 names the new cases), `docs/product-spec.md`, `web/README.md`.

Decision: the server looks for a decision before it refuses the amount and never makes a new one for it. Only a request that an older server still works on could be recorded afterwards. Its time limits add up to about 25 seconds, so 60 leaves room. The page uses a clock that is never set back.

Tests: four in `transfer-recovery.test.mts`, one in `batch.test.mts` and one in `history.spec.ts`. The mock API of the browser tests now refuses small amounts like the server. Three of the five unit tests failed before the change. The other two guard what must not change. The browser test was only run after it.

Checked on the uncommitted tree, Windows Node, installed Chrome, WSL Ubuntu 24.04: typecheck, lint and build ok, 115 unit tests and 201 browser tests passed (three workers). Real server and PostgreSQL: FLOW-001 14 passed, evals 7 passed.

NOT RUN again: the Go, database and operations groups. They passed earlier today and no Go, SQL or script changed since. `check.sh api` is still not run, its validator is not installed. No independent review.
