<!-- nexxo-fp: 332b67c0 -->
# Stabilize the history cost test

Tool: Claude Code
Model: claude-opus-5-6
Task: Apply the approved fix for the unstable TestHistoryIndependentCost, then commit it, the asset cache and the web redesign locally on main.
Files: test/money/http/cost_test.go and this log.

The test scanned the whole ledger on the admin connection just before measuring. PostgreSQL could publish that scan up to a second later, inside a measured call. The test now flushes those statistics before it measures. The limit of 200 rows and every other assertion are unchanged. The [cache log](20261222-145207-cache-hashed-assets.md) holds the two controls that showed the cause.

Checks: sh test/money/http.sh ran six times, three at once, on WSL Ubuntu-24.04 with disposable PostgreSQL 18.6. Every run exited 0 with 62 passes, zero skips and at most 44 rows read. gofmt and go vet ./test/... were clean.

The candidate approved the fix and a local commit on main on 2026-12-22. No push is authorized.
