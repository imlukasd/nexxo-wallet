<!-- nexxo-fp: 9bcd8bec -->
# RELEASE-003 | Audit of the shipped history

Tool: Claude Code
Model: claude-opus-5-6
Task: Check the public history, its attribution, logs and evidence before the submission (LOG-01).
Files: README.md, tasks.json and this log.
Audited revision: 18466badbf5508c7acfff6da669699ceaa9e2c83, 150 commits. Git object of db/: 6ebfc6b15d4c2fcebf19f59a98cd3b2e81e1993c, of api/openapi.yaml: 1abdbec0215f31f7a6189a324a4ac0739ae58928, schema version 16. Test results: 20261230-024601-release-002-final-check.md.

| Check | Result |
|---|---|
| Public branches | Nine. All others are contained in main |
| Agent line | On 147 of 150 commits. 593bece, ec15b8d and ecb14f5 are merges made on GitHub without it, as the README says |
| Other attribution lines | None |
| Fingerprints | Every one present is right. Without one: 10 binary files, four JSON or lock files, go.sum and the text of the font license |
| Logs | Every finished task is named in at least one. None was changed after its commit |
| Evidence on the board | Every log exists and every revision is in main, except SETUP-001, which came before the repository |
| Cases | All 46 of the catalogue belong to a task and have a recorded pass, with SHIP-01 and LOG-01 of today |
| Relative links in documents | None broken |
| Parallel work | Sign-in and the page both start from 1144308 and have commits between 20:39 and 22:25 on 2026-12-16, local time |

## What Git cannot show

- Names and times in commits are set on the author's machine. The Agent line is a statement, not proof of who wrote the code.
- Most later approvals were given in chat. The board quotes them, and nobody outside can check them.
- The preparation before the first commit is described in the README, not in this history.

This log, the README and the board are committed after the audited revision and change no code.
