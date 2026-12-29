<!-- nexxo-fp: 91393db2 -->
# MONEY-012 and WEB-008 | review against the transfer rules

Tool: Claude Code
Model: claude-opus-5-6
Task: The candidate asked whether the uncommitted changes on ui-greek-dots break the backend transfer rules, and for a full test run. Only this log was added. No code, test or document changed, and nothing was committed.

Reviewed: the whole diff of cmd/, internal/, api/, test/ and scripts/, the new Go files, and the transfer and read logic of web/. db/ is unchanged, so the ledger functions, locks, unique keys and grants are the ones of main.

Result: no broken transfer rule found. Two findings, not fixed:
1. A single transfer or list below 10,000 VND that a tab saved before the rule, and that the server never recorded, stays "Outcome unknown" in that tab. The lookup gives 404, every retry gives 400, and session.ts keeps a refused retry open. The tab cannot send anything else. No money moves. Shown with a throwaway probe of createTransferSession and a stubbed server for a single transfer. The list follows from the same code and was not probed. MIN-01 covers only an old payment that was recorded.
2. API-01 in docs/invariants-and-tests.md still says "Test valid 1 and 1000000", which contradicts MIN-01.

Checked on the uncommitted tree at 6d7689b, diff SHA-256 88d13c02 before and after the runs. WSL Ubuntu 24.04, Go 1.27.4 offline, PostgreSQL 18.6, static Goose v3.30.2 built outside the repository, Windows Node, installed Chrome:
- check.sh go with the race detector: exit 0.
- check.sh db: 10 suites, 558 passed, 0 skipped.
- check.sh ops: 15 scripts, 119 passed, 0 skipped.
- check.sh browser on port 8094: FLOW-001 14 passed, evals 7 passed.
- Web: typecheck, lint and build ok, 110 unit tests and 200 browser tests passed. The first browser run failed all 200, because the Chromium build that Playwright needs is not installed. The second used WALLET_BROWSER_CHANNEL=chrome.
- check.sh secrets: no leaks in the commits. It does not read uncommitted files.

NOT RUN: check.sh api, because its validator is not installed.
