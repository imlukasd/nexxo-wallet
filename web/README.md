<!-- nexxo-fp: d048cb61 -->
# Nexxo Wallet web

This React client uses the [frozen API](../api/openapi.yaml) on its own origin. All amounts are simulated VND. The browser suite intercepts requests inside isolated test contexts only. The production bundle never substitutes fixtures for a failed request.

## Local checks

Run these commands from `web/` with Node 24.14.1 and npm 11.11.0. Use the committed lockfile.

```powershell
npm.cmd ci --ignore-scripts
npm.cmd run typecheck
npm.cmd run lint
npm.cmd test
npm.cmd run build
$env:WALLET_BROWSER_CHANNEL = 'chrome'
npm.cmd run test:browser
```

The browser suite uses installed Chrome with that environment variable. For the default Playwright Chromium, omit the variable and install the matching browser with `npx playwright install chromium`. The suite starts and closes a loopback-only Vite preview at `http://localhost:8082`. Leave that port free. Rebuild after editing source. To watch the controlled signup and transfer path, append `-- --headed -g "keyboard signup"` to the browser command. Only use synthetic credentials.

Use the dedicated `wallet-web` profile for manual work. Localhost cookies span ports. Keep profiles and cookie jars separate across lanes and actors. Automated tests use fresh ephemeral contexts and do not access an existing profile. A manual `npm run dev` or `npm run preview` starts only the frontend. It cannot authenticate users without a same-origin API. For integration the host must serve `dist/` and all `/v1/` endpoints together. The frontend never connects to PostgreSQL. The integration lane owns the server, migrations and deployment.

## Safety model

- Session identity comes from the server. The browser supplies the cookie and Origin. The client adds the write header to JSON POSTs and sends the expected actor on wallet, receipt and transfer requests. Login, logout and identity changes invalidate older work. On focus or page restoration the private view stays hidden pending a session read. Keyboard focus then returns to the same element if it still exists. Another user always gets a new view. Wallet request numbers reject stale pages. A repeated authorization failure cannot trigger unlimited identity checks.
- Inputs are checked without trimming monetary strings. Only canonical integers from 1 to 1000000 can be sent. Formatting uses BigInt for exact balances. A page has at most 20 posted entries. Only the server-provided next cursor advances the page. Refresh replaces the pages. A receipt has no timestamp in this contract.
- The review freezes the recipient, actor and amount. A user confirmation synchronously records one UUIDv4 and the five pending fields in actor-specific sessionStorage before issuing the POST. The phase changes before awaiting the network. A remount can only read. The controller serializes checks and retries and excludes operations after settlement. A transport failure leaves the outcome unknown. A 404 may precede settlement. Manual retry can execute the original instruction for the first time.
- A list of people shares that pending slot and controller. Its key belongs to the draft in `draft.ts`, which the tab keeps across a reload. Confirming moves the list out of the draft, a stored refusal moves it back under a new key. A first request that was refused before it was stored returns it with the same key. Nothing else unlocks it. See the [state table](../docs/product-spec.md#browser-state-machine).
- What an assistant prepared shares the slot and controller too. Its key and lines come from the server, and its record names the prepared transfer, so the tab's own draft is never touched. If its receipt is missing, the page reads the state of the prepared transfer. Only a declined or expired one ends the attempt. The list of waiting ones is read together with the balance and never on a timer, because that request extends the session.
- The client checks actor, key, recipient, amount, VND, status, outcome and any known decision ID. A 200 receipt can represent a denial. A conflict or mismatched receipt blocks resubmission. If cleanup fails, preserve the visible receipt. Exceptional cases store a separate lookup-only marker for that actor and key, including a known decision ID when available. If storage also refuses the marker write, the guard survives only in the current document.
- Closing a tab, clearing storage, losing storage access or starting another tab can break continuity. Inspect activity before starting a new intent. An independently generated key can transfer money again. The client cannot prove that a previously unseen ID belongs to the key if the server falsifies the mapping. Independent checks must reconcile both histories and ledger entries with the stored decision. No frontend check proves database atomicity, actual cookie revocation or authorization.

## Implementation and evidence

`src/api/` validates untrusted responses. `src/features/transfer/session.ts` owns the pending record and settlement of transfers and lists. `Batch.tsx` holds the screens for a list and `Prepared.tsx` those for what an assistant prepared. React owns forms, focus and presentation. `src/features/wallet/ledger.ts` derives the balance after each loaded entry from the first page's balance. It shows no figure when the loaded history does not add up. `src/styles/` holds one stylesheet per screen group. `src/Glyphs.tsx` draws the moving glyphs over the wallet cover with WebGL2. The photo below is complete on its own, so a browser without WebGL loses only the glyphs. The motion rests within five seconds, wakes when the pointer moves over the cover or the balance changes, and stops while a dialog is open. With reduced motion it is one still frame. Without a graphics card it draws half of the frames. In the balance replay the same glyphs form the land under the line. `src/coin.ts` draws the coin that shows how a transfer stands. It leaves the balance, spins while there is no answer, lands on the receipt when the money moved, falls apart when it did not and rests on its edge while the outcome is unknown. It never delays an answer or takes a click. `src/seal.ts` draws the seal of a receipt from the transfer ID, so both people see the same one. It helps to recognize a transfer and proves nothing. The balance on the page is always the exact figure, also while its digits move. `tests/*.test.mts` exercise the contract and transfer session using Node's built-in test runner. `tests/browser/` exercises the rendered components and user flows using controlled responses. Clipboard writes are replaced with a local test double. Browser traces, automatic screenshots and video are disabled.

React and React DOM are the runtime dependencies. Vite builds the assets. TypeScript 6 fits the supported range of typescript-eslint 8.76.0. Types, lint tooling and Playwright stay in development dependencies. Inter 4.1 is bundled under the [SIL Open Font License](src/assets/fonts/OFL.txt) as a subset with Latin and Vietnamese letters and weights from 400 to 700. The three wallet covers are AI-generated images that the candidate confirmed may be reused. The server lets browsers keep files with a content hash in their name for a year. The page, `mark.svg` and all `/v1/` responses stay `no-store`. Keep files in `public/` free of names that look hashed. Nothing loads from another origin. Theme and cover choice are the only values in localStorage.
