<!-- nexxo-fp: 2059fc8e -->
# Cache web files that carry a content hash

Tool: Claude Code
Model: claude-opus-5-6
Task: Let browsers keep hashed web files, as approved by the candidate on 2026-12-22, and record the source of the cover images.
Files: cmd/wallet/main.go, cmd/wallet/main_test.go, scripts/flow001/payment.mjs, docs/architecture.md, web/README.md and this log.
Status: In the working tree, not committed. Follows the [redesign](20261222-144545-web-redesign-v3.md).

## Decision

Files under /assets/ whose name ends in an eight-character Vite hash are sent with "public, max-age=31536000, immutable". The page, mark.svg, unknown files and every /v1/ response keep no-store. The pattern reads the name only. A file placed in web/public with a name that looks hashed would be cached for a year, so web/README.md warns against it.

The candidate stated that the three cover images are AI-generated and may be reused. This closes the license question in the redesign log. No independent proof was requested.

## Checks

WSL Ubuntu-24.04, Go 1.27.4, Docker 29.9.2, Goose v3.30.2, installed Chrome on Windows.

| Check | Result |
|---|---|
| TestAssetCaching on the old handler | failed for the three hashed names only |
| sh scripts/check.sh go, with the race detector | exit 0 |
| sh scripts/check.sh browser | both suites exit 0. The payment flow reads the real headers of css, js, webp and woff2 files, the page and /v1/wallet |
| scripts/ops001/start.sh, container image | exit 0, 2 passed |
| db group | five suites exit 0. test/money/http.sh failed once, explained below |

The saving on a repeat visit was not measured. The other ops scripts, the api and secrets groups and CI did not run.

## Unstable test found, not changed

test/money/http.sh failed in TestHistoryIndependentCost/formerly_busy_wallet_own_plan: 14,050 ledger rows read against a limit of 200. This is most likely also the unexplained failure in the redesign log, which had the same 57 passes.

The test itself scans the whole table through f.journal on the admin connection just before it measures. PostgreSQL publishes the statistics of that connection up to a second later, so the scan can land inside a measured call. Two temporary copies of the suite confirmed this:

- With a pause of 1.1 seconds in the first measured call, all five cases failed with 12,049 or 14,049 rows.
- With the same pause and a forced statistics flush on the admin connection after f.journal, all five cases passed with at most 44 rows.

The wallet query is not at fault. The proposed fix is that one flush in test/money/http/cost_test.go. It awaits the candidate's approval.
