<!-- nexxo-fp: 0c9a2674 -->
# Page | the hidden balance, the PIN text and a card for later visits

Tool: Claude Code
Model: claude-opus-5-6
Task: The candidate reported that hiding the balance makes its dots jump to the top of the overview, and asked for a small card in a corner on later visits that the user can turn off. Then they asked to commit, push to main and deploy once every test is green.
Files: web/src/components.tsx, web/src/features/wallet/Intro.tsx, WalletScreen.tsx, web/src/styles/dialog.css, web/README.md, web/tests/browser/{intro,screens,pin}.spec.ts, fixture.ts, scripts/flow001/*.mjs, test/evals/isolation.mjs, recovery.mjs and this log.

## Two faults of the same kind

| Fault | Cause | Since |
|---|---|---|
| The dots of a hidden balance sat at the top of the cover, also in the transfer dialog and the replay | The mask and the moving scene shared the class `dots`, which is placed absolutely | b20bf3f (WEB-008) |
| The text of the screen that creates a PIN was cut off on a wide window | The film dialog took the class `intro`, which that text already had. Found while fixing the first one | 007b811 |

No test saw either, because the tests read text and not places. Both were photographed before and after the change. The mask is now `maskDots`, the film `promo`. New tests measure where the hidden balance is drawn and that the PIN text stays inside its dialog. They were not run against the old styles.

## The card

After the first offer, every later visit shows a small card at the lower right. It opens the film or is turned off for this browser. It blocks nothing, leaves when the menu of a small screen opens and stays away on a server without assistants. The account keeps its link to the film.

## Checks

Windows 11, installed Chrome, real server in WSL with a disposable PostgreSQL.

| Check | Result |
|---|---|
| Types, lint, build, 115 unit tests | Passed |
| Whole browser suite, 4 workers | 211 passed |
| INTRO-02, INTRO-06 and the hidden balance, ten times under load | 60 passed |
| `scripts/flow001/browser.sh`, `test/evals/browser.sh` | Passed, 14 and 7 steps |

INTRO-02 failed twice in one earlier run, in the first two tests after a fresh start of the browser. It did not come back in the 9, 60 and 211 runs above and the cause is not known.

## Limits

- Not tried in Safari, Firefox or on a real phone.
- The older suites turn the card off. Only intro.spec.ts tests it, with a mocked server.
