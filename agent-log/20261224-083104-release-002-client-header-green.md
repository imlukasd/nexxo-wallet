<!-- nexxo-fp: 47c94b0f -->
# RELEASE-002 | Limits that follow the client behind Railway

Tool: Claude Code
Model: claude-opus-5-6
Task: Read the client from X-Real-IP on a host whose extra hop makes X-Forwarded-For unusable.
Files: internal/edge/client.go, internal/auth/{http,service}.go, cmd/wallet/main.go, cmd/wallet/main_test.go, internal/edge/realip_review_test.go, internal/auth/realip_review_test.go, README.md, docs/local-development.md, docs/security.md and this log.
Status: Implemented and checked on 059c25e2870c1f4a8b882131ed1b69538b937b1f plus the files above, not committed when this log was written. The task stays in progress: nothing was published or deployed.

## Decisions

On 2026-12-24 the candidate approved the [failing tests](20261224-081200-release-002-client-header-red.md) and their local commit. They also approved removing the temporary probe from Railway, which is done, and disconnected the repository there, so a push no longer deploys.

- WALLET_CLIENT_HEADER=X-Real-IP selects the new mode. Unset keeps the old behaviour. Any other value, or the setting in local mode, stops the start.
- The header counts only from a peer in WALLET_TRUSTED_PROXIES. A missing, repeated, malformed, zoned or unspecified value, or an address of a proxy, answers 503 before anything is counted. It never falls back to X-Forwarded-For.
- Listing the measured hop ranges instead was rejected: two edges used unrelated ranges, and an unlisted one fails silently.

## Checks

WSL Ubuntu-24.04, Go 1.27.4 offline, PostgreSQL 18.6, Windows Node and installed Chrome. Static Goose v3.30.2 was copied from the project's own migration image, SHA-256 e8de047511aa4f79f72cb82b5b24ca27df7ea0c65b7cd6971045d2e6d8852706.

The tested tree, without agent-log/ and tasks.json, has diff SHA-256 2e5a293a5f5b551048aa1c51418908654717295ff10cbd8c646027ca97f95ec9 against bd7d400. Only one README link changed afterwards.

| Check | Result |
|---|---|
| check.sh go | exit 0, 53 top-level passes in cmd and internal with the race detector, only the opt-in measurement skipped there. Database tests skip in this group by design |
| check.sh db | exit 0, 6 suites, 245 passed, 0 skipped |
| check.sh ops | exit 0, 12 suites, 67 passed, 0 skipped. tls.sh has 8 |
| check.sh browser | exit 0, 2 suites, 9 passed, 0 skipped |
| Web typecheck, lint, unit, build, browser | exit 0, 46 unit and 66 browser tests |
| check.sh api | NOT RUN: no local validator. The contract is unchanged, SHA-256 31d74f820c8bd62241d2b613864483c6488b1aeab364f9828c2bf92f7f833d27. The candidate reported that CI passed at bd7d400. The agent did not see the run |
| check.sh secrets | Passed at bd7d400. It reads commits only, so it must run again after this one |

The four locked test files are identical to 059c25e. That commit also holds the placeholder that made the Red run possible: RealIP called the old resolver and the RealIP field was unused.

Nine faults, each in a disposable copy, failed the test meant for them: peer not checked, fallback to X-Forwarded-For, two header lines accepted, proxy address accepted, setting ignored in auth, setting not passed on in main.go (only tls.sh sees this), X-Real-IP preferred in default mode, limit key including the peer, and password change with its own lookup.

Failures on the way: the first db run lacked Goose, and one planted fault did not compile. Both were repeated.

## Existing tests changed

main_test.go passes one more argument to walletRoutes. No assertion changed.

## Operability

- Logging: every refusal writes an auth event with request ID and cause, never an address or header value. TestUnresolvedRealIPFailsVisibly and TestPasswordChangeFollowsRealIP prove it.
- Cost: one header lookup and one address parse per request. Limiter capacity is unchanged.
- Locks: no database statement or row lock changed.

## Independent review

A read-only wallet-reviewer wrote 15 expectations from the documents of bd7d400 and the host measurements, then read the diff, then the results. It found no defect in how the client is found, and it ran nothing itself.

| Finding | Severity | Result |
|---|---|---|
| The guide missed two silent mistakes: forgetting the new setting, and selecting it on a host that passes the header through | Medium | Documented, with a release check that forges both headers |
| No test proved that the default mode ignores X-Real-IP | Medium | PROXY-12 |
| Password change was untested and undocumented in this mode | Low | PROXY-14 and both documents |
| Limit tests never changed the peer | Low | PROXY-13 |
| Zoned and unspecified addresses were accepted | Low | Refused, PROXY-15 failed for 5 of 7 values before the fix |
| The guide overstated which forged headers Railway drops | Low | Corrected |
| README pointed to the log of older code | Low | Points here |

## Remaining gaps

- The change has not run on Railway. The released app must show separate limits for two networks, and that a forged X-Real-IP or X-Forwarded-For does not reset one.
- Railway does not document the peer range 100.64.0.0/10. If it changes, sign-in fails visibly.
- No IPv6 caller was measured. The probe name had no IPv6 address, so check the released name.
- The default error log of the HTTP server can contain a peer address if a handler panics. This is older than this change.
