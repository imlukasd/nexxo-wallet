<!-- nexxo-fp: 21a11545 -->
# SETUP-003 | Open Foundation pull request

Tool: Codex CLI
Model: GPT-6
Task: Back up local main, push only the reviewed foundation revision to the private repository and open the first pull request for human review.
Files: This log only. The pull request contains the existing five SETUP-003 commits.
Checks: Git ancestry and whitespace, clean checkout verification, workspace tests, Gitleaks, provenance and GitHub API confirmation.

## Local verification

On 2026-12-16 at 15:15:05 UTC the local backup branch backup/main-before-foundation-pr pointed to 0fc0176024c36633ba92554a145efd81bcb91482. The foundation branch pointed to 1144308df21713c66ef9c01c6ae836a9b50fbf1b. The workspace progress check succeeded and all 22 workspace tests passed.

Gitleaks 8.28.0 reported zero findings for both the five incoming commits and all seven commits through the foundation revision. The Linux x64 archive SHA-256 matched a65b5253807a68ac0cafa4414031fd740aeb55f54fb7e55f386acb52e6a840eb. Provenance passed seven snapshots. The approved test files matched 4b848a9. The initial Windows checkout listed six Go paths under gofmt. Repeating with core.autocrlf=false in a disposable clone confirmed LF in the index and working tree and no formatting differences. Go 1.27.3 build, vet, tests and race tests passed for both packages under WSL.

## Remote verification

At 2026-12-16 15:18:44 UTC the GitHub API confirmed [PR 1](https://github.com/imlukasd/nexxo-wallet/pull/1) open and unmerged, with 5 commits and 15 changed files. The head was foundation at 1144308df21713c66ef9c01c6ae836a9b50fbf1b. The base was main at 7978ad717dba753af0145c64bd599fc8a9e60ddf. Only the foundation branch was pushed. No visibility change, merge or deployment.
