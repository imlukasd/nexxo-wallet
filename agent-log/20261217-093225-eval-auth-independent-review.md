<!-- nexxo-fp: 3911a4f5 -->
# Independent review of EVAL-001 and AUTH-001

Tool: Codex CLI
Model: GPT-6
Task: Independently review the receipt evaluator and authentication cleanup on main.
Files: This review log only. All experimental variants were confined to disposable copies.
Checks: Two independent reviewers examined d7de914d59bbedfce606b3d155670c04ebc0c2b3. The application matches 5dbce58. Main checked the diff, original locked tests and additional controls.

## EVAL-001

The independent evaluator reviewer found no blocking defect. Go 1.27.4 in WSL passed go test -mod=readonly -v -count=1 ./test/evals with both original tests and nine subtests. Supplemental cases passed for two actors sharing a key, duplicate rows, ambiguous reference intents or IDs, a missing reference ID, a changed key and reversed receipt order with swapped IDs. The final wrapper exited 0 after correcting a CRLF issue in temporary tooling. Low-priority coverage gap at test/evals/receipts_test.go:54. The committed suite does not retain the shared-key and malformed-reference controls. Synthetic receipt comparison does not establish live settlement.

## AUTH-001

The independent Auth reviewer found no blocking defect and reported passing internal/auth tests and 68014 Go and JavaScript NFC comparisons. Main separately compared 31592 Unicode 17 inputs with Node, including canonical decompositions and sequences of marks, and checked repeated normalization. No discrepancies were observed. These samples are not a proof across browser versions. A hash created under the old stream-safe behavior may require a password reset.

Main extended the lock observation in a disposable copy of test/auth/resolve_test.go. In two fresh runs of the isolated PostgreSQL fixture, the waiting SELECT was gone after pool recovery while the blocker still held its lock.

Low-priority regression coverage gap at internal/auth/identity_test.go:13 and test/auth/postgres_test.go:124,166. The current login and me handlers both call the correct helper. A disposable variant of internal/auth/http.go:120 returned only user.id for GET /v1/me, omitting the handle required by api/openapi.yaml:409. Both go test -count=1 ./internal/auth and sh test/auth/postgres.sh still exited 0. An additional exact response check passed on the original and failed on the variant with "me contract mismatch". Recommend matching the entire identity JSON for login and me at the handler boundary.

No production or test changes, board transition, candidate understanding decision or release authorization.
