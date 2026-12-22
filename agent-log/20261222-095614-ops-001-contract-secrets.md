<!-- nexxo-fp: 5cd7e77a -->
# OPS-001 | Contract and secret checks in CI

Tool: Claude Code
Model: claude-opus-5-6
Task: Close the two checks that the implementation plan requires and Wave C left open: pinned OpenAPI 3.1 validation with a broken-reference control, and a pinned secret scan of the full history.
Files: scripts/check.sh, .github/workflows/ci.yml, scripts/api/requirements.txt, scripts/ops001/gate.sh, docs/local-development.md and this log.
Checks: Both new groups and the affected local groups exited 0. CI has NOT RUN on GitHub.

The candidate approved the scope, the added cases in gate.sh and the downloads from PyPI and Docker Hub on 2026-12-22. The candidate then approved this commit, a push to branch ops-001 and a pull request, without a merge. Base: 11e61ece5f6c042d87adc42fb57441fa86eeb375.

## Choices

- openapi-spec-validator 0.9.0 and Gitleaks v8.24.3 were already used by hand in SETUP-003 and AUTH-002. The scanner keeps the image digest from AUTH-002.
- The Python lock holds one wheel hash per package, for Python 3.12 on Linux x64, which is what ubuntu-24.04 runners provide. Another Python version or platform fails to install instead of resolving something else.
- The api group always runs its control: the same contract with one reference that leads nowhere must be rejected for that reason.
- The secrets group refuses a shallow clone and a scan of zero commits, runs without network and redacts what it finds.

## Verification

WSL Ubuntu-24.04, Python 3.12, Go 1.27.4, Docker 29.9.2. Input is 11e61ec plus:

- scripts/check.sh f87e72643151d21602d753ddc9f840e5708ba5f58daebc5721050bb7a9f787ca
- .github/workflows/ci.yml 118f85d0d72175fba01c125ce9bf5673b8e93b8e1526cc86733d7a9a994705a2
- scripts/ops001/gate.sh 4edf48c973310b634e71e9ce566f548daef764d6d8c662d099148891903a0597
- scripts/api/requirements.txt 36998c23bd4b55b9ad51b7da1412a126dc5d00dcd6cc536ff0222e4f1eaf221e

| Command | Result |
|---|---|
| gate.sh before the change | exit 1, "a valid contract is red": the group did not exist |
| install from the lock with --require-hashes | exit 0 in an empty directory |
| sh scripts/check.sh api | exit 0, contract 8716da1fd981fc73f66fe4151cf91cd20ce433288ea013b5fe06ed6417be9ee6 valid, control rejected |
| sh scripts/check.sh secrets | exit 0, 74 commits scanned, no leaks. Git lists 77 on all refs, and the three merge commits match the difference |
| sh scripts/check.sh ops | exit 0, 10 suites, 43 passes, zero skips |
| sh scripts/check.sh db, browser, go | exit 0: 223, 8 and 36 passes |
| sh scripts/check.sh web | REUSED from Wave C, no web input changed |

Faults caught by gate.sh: accepting a broken reference, accepting any failure as the control, allowing a shallow clone, printing the secret, ignoring the scanner's exit code and dropping either group from CI. The first attempt at the broken reference fault crashed the script instead of testing the control, so it was repeated.

## Remaining risk

- CI NOT RUN. The pip install and the image pull are unproven on a runner.
- Gitleaks matches known patterns. No finding is not proof that no secret exists.
- The scan covers commits, not uncommitted files. It appears to skip merge commits, so a secret added only while resolving a merge would be missed.
- No independent review: the change touches no wallet, identity or money code.
