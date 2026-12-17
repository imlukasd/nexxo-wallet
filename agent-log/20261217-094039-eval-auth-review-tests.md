<!-- nexxo-fp: 157b512c -->
# EVAL-001 and AUTH-001 | Review coverage

Tool: Codex CLI
Model: GPT-6
Task: Add regression coverage for the two gaps in the [independent review](20261217-093225-eval-auth-independent-review.md).
Files: test/evals/reference_test.go, test/auth/identity_http_test.go and this log.
Checks: WSL Go with offline modules, isolated PostgreSQL and eight negative controls in a disposable Linux copy.

Base main d7de914d59bbedfce606b3d155670c04ebc0c2b3. The tests extend the existing suite in separate files. Production code, prior tests and the OpenAPI contract are unchanged.

## Evaluator

The reference decisions bind the same key to different actors. Reversing the order must pass. Substituting a key or swapping IDs across actors must fail. Ambiguous references must fail validation before any comparison, even if the observation repeats the error.

go test -v -count=1 ./test/evals passed four tests and twelve subtests. In a temporary copy, go test -count=1 -run 'TestIntentKeyIsScopedToActor|TestRejectAmbiguousReferenceDecisions' ./test/evals exited 1 for each of four faults. Ignoring the actor failed at reference_test.go:11. Bypassing checks for a repeated ID or an empty ID returned nil at line 41. Bypassing duplicate actor/key validation returned an observation error instead of a reference error at the same line.

## Identity HTTP contract

A separate database in the disposable PostgreSQL container models only the columns needed by the two handlers. Each of two accounts logs in through the registered HTTP middleware and presents the resulting session cookie to GET /v1/me. Both responses must have status 200 and exactly the expected user.id and user.handle. Failures omit the response body and cookie.

sh test/auth/postgres.sh passed. In a disposable copy the same script restricted to TestIdentityHTTP exited 1 for each of four handler faults. A missing handle or incorrect handle on /v1/me and an additional top-level or nested field on /v1/login each failed the corresponding identity JSON assertion for both accounts. The original helper-only test had missed the absent handle. The HTTP status and JSON assertions report separately.

After restoring the temporary files and comparing their bytes to the checkout, gofmt -l . was empty. go vet ./..., go test -count=1 ./..., go test -race -count=1 ./... and sh test/auth/postgres.sh all exited 0. Ordinary Go tests skip the database fixture. The independent database run covers session behavior and the HTTP response contract, not integrated signup or the ordered migration sequence. No task closure or candidate approval is recorded.
