<!-- nexxo-fp: 35228f93 -->
# Page | the offer to watch the film about AI assistants

Tool: Claude Code
Model: claude-opus-5-6
Task: The candidate asked for a popup 15 seconds after the wallet opens, whatever the user is doing, that leads to their film about the assistant. They asked to skip the brief and to make a click more likely.
Files: web/src/features/wallet/Intro.tsx, WalletScreen.tsx, Assistant.tsx, web/src/App.tsx, web/src/styles/dialog.css, web/src/assets/video/, web/README.md, web/tests/browser/intro.spec.ts, fixture.ts, screens.spec.ts, scripts/flow001/*.mjs, test/evals/isolation.mjs, test/evals/recovery.mjs and this log.
Status: Not deployed. The board has no row for this task.

## What it does

- The offer opens over anything, also a payment. It is a dialog of its own, so the payment keeps its fields and focus. The heading takes the focus, so keys of somebody who is typing choose nothing.
- A click loads the film (1080p, 4.2 MB instead of 19 MB). A silent loop of 87 KB stands in the offer. With reduced motion it is a still picture.
- "Connect Claude" opens the steps to connect. During a payment they open after it is closed.
- It appears once per browser. The account keeps a link to the film. A server without assistants offers nothing. The question whether to stay signed in comes first.

## Checks

| Check | Result |
|---|---|
| Type check, lint, build, 115 unit tests | Passed |
| Whole browser suite in Chrome | 210 passed, 1 failed: a test that lists localStorage met the mark that the fixture now sets. Its setup was changed, not its assertion |
| Then the suites for screens, assistant and this offer | 33 passed, 1 failed on a race inside the new test. Fixed, then the new suite passed five times in a row (35 of 35) |
| `scripts/flow001/browser.sh` on a real server | First run stopped at a sign-up over the API while the browser suite ran beside it. The cause was not established. Alone it passed |
| `test/evals/browser.sh` | First run did not start, because two builds collided. Alone it passed |

## Limits

- The older suites and both real-server flows switch the offer off, because it would cover a page after 15 seconds. Only intro.spec.ts tests it, with a mocked server.
- The film was played in Chrome only. The Chromium of Playwright, which CI uses, has no H.264. There the test checks the message instead, and that branch was not run.
- The film has sound but no captions. Its sound was not reviewed.
- The original file `Nexxo in Claude.mp4` still lies in web/src/assets/video. The page does not use it, and it should not be committed.
