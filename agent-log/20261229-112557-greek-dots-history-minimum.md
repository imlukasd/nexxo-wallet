<!-- nexxo-fp: ae28f389 -->
# MONEY-012 and WEB-008 | minimum, history by time and the page drawn from dots

Tool: Claude Code
Model: claude-opus-5-6
Task: Before the release the candidate asked for a minimum transfer of 10,000 VND, a date filter in the activity, moving dot art that is truly drawn from dots, a clean balance replay by hour, day or month, a sign-in page with an endless flight in an ancient Greek theme, and a general review of the interface. The candidate asked to see everything once at the end. Nothing was committed, pushed or deployed for this log.

Changed on the server: `internal/edge/amount.go` holds the minimum. Single transfers, lists and prepared transfers check it before the PIN. A key that already has a decision still answers with it. `internal/money/history.go` adds `GET /v1/activity` and `GET /v1/balances`. No migration: the indexes of 013 serve both.

Changed on the page: `web/src/dots/scenes.ts` and `web/src/Dots.tsx` replace the glyphs over photos. `web/art/` makes the frames of Pegasus and the still pictures. New overview, replay and activity (`Overview.tsx`, `Replay.tsx`, `Activity.tsx`, `Bars.tsx`, `calendar.ts`, `read.ts`, `board.css`), and a new sign-in page. A saved cover that no longer exists keeps the chosen theme.

Removed: `Glyphs.tsx`, `cursor-light.ts`, `Plot.tsx` and the three old cover photos.

Changed tests, each because the behaviour changed on purpose:
- Amounts below 10,000 VND were raised in `test/money/http`, `test/evals`, `test/agent/http`, `test/hot`, `test/pin`, `scripts/ops001`, `scripts/flow001/assistant.mjs`, `batch.test.mts`, `prepared.test.mts`, `batch.spec.ts` and `batch-review.spec.ts`. Refusal cases for 1 and 9999 were added.
- UX-03c allows the cover to move for fifteen seconds instead of five. UX-03 names the new covers and elements. UX-03g no longer measures the small chart, which left the cover.
- UX-04h and the replay test step through days instead of transfers. UX-04h no longer expects moving land, because the replay has no scene.
- PREP-05 loads older entries from the activity. FLOW-001 counts the opening credit in the list only, because a tile names it too, and accepts a canvas or a still picture on the cover.
- The unit test of the old chart heights went away with that chart.

Added tests: HIST-01 and MIN-01 on PostgreSQL, in the unit tests and in the browser, UX-05 in the browser, and a FLOW-001 step that reads activity and replay from the real server.

Also: `api/openapi.yaml`, `docs/`, `README.md`, `web/README.md` and two tasks on the board. A formatting slip in one test file was found by the Go group and fixed.

Checked on the uncommitted working tree, Windows 11 with WSL Ubuntu 24.04, Chrome and disposable PostgreSQL:
- `check.sh go` with the race detector: ok, 58 tests in `cmd` and `internal`.
- `check.sh db`: 10 suites, 558 passed, 0 failed, 0 skipped.
- `check.sh ops`: 15 scripts, 119 passed, 0 failed, 0 skipped.
- Web: typecheck, lint and build ok, 110 unit tests and 200 browser tests passed. After that only the position of the default cover changed, and the 13 tests on contrast, layout and motion passed again on the final build.
- Real server: FLOW-001 14 passed after its assertion about the opening credit was corrected, `test/evals/browser.sh` 7 passed.
- Screens were looked at in light and dark from 320 to 1440px.

NOT RUN: `check.sh api`, because its validator is not installed here. A script only resolved all 411 references of the contract. `check.sh secrets` reads commits, so it waits for one. Making the Pegasus frames from a video is written but was never tried with a real one. No independent review.
