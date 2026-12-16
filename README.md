<!-- nexxo-fp: e6b5c71c -->
# Wallet · Demo VND

**Implementation status · planned.** This is the reviewer outline. Replace it with verified instructions and evidence at release.

[Live app] · [Public repository] · [License] · [Evidence for tested revision]

Replace every bracket with verified information. Remove drafting instructions before publication. Use English. Describe only what shipped.

## Try it in two minutes

1. Create two fresh demo handles in separate browser profiles. Use unique demo passphrases. Each starts with 1,000,000 simulated VND.
2. From the first account, send 120,000 VND to the second. Review the recipient and amount, then confirm.
3. Refresh the second profile. Expect 880,000 and 1,120,000 VND respectively. Match the same transfer ID in both histories. Sign out and sign back in.
4. [Link to the actual response-loss test, including a command a reviewer can run.]

## Run locally

[Prerequisites and versions tested, port and cold-start time.] From the cloned project root run

```bash
docker compose up --build
```

[URL, how to stop without deleting data, how to run tests using an isolated database.]

## What I chose to build

[Scope, explicit exclusions and why test funds are sufficient. Stack. Deployment boundary. One concrete design you rejected and the requirement that would change your decision.]

## Where money can change

[Link to the seed writer, send writer and schema. Explain the two legs, amount precision, actor trust boundary and database role. Explain what happens to simultaneous sends, a lost COMMIT response and a replay of a denial. Name the limits of browser recovery.]

## How sign-in works

[Sign-in choice and UX. Actual algorithm and cost, salt, session randomness, digest, cookie flags, rotation, revocation, expiry, CSRF, throttles, secrets and TLS. Document what was tested and what you would add next.]

## Evidence

| Question | Reproduce | Observed on SHA | Limitation |
|---|---|---|---|
| Would we catch two swapped recipients with unchanged balances? | [command] | [intent mismatches] | [scope] |
| Can two 600k sends spend 1M twice? | [command] | [counts, balances, blocking observation] | [scope] |
| Can identical amounts hide swapped receipts? | [command] | [two distinct IDs matched to original actors and keys] | [scope] |
| What if a 201 is lost? | [command] | [same receipt and journal count] | [scope] |
| Can another session spend or read as me? | [command] | [statuses and final state] | [scope] |

[Link to actual unit, integration, browser, black-box eval and CI checks. Explain sampling, failures and anything unrun.]

## How I directed the agents

[Link to agent-log/. Name actual tools and models, ownership, overlapping work intervals, base revision, integration strategy and how independent evals were designed. Include time spent on preparation and implementation, reused material and deviations.]

### Where I stepped in

[One real observation. Which assumption did you challenge? What evidence changed or confirmed your decision? Which revision and rerun support it? Keep this short and link the proof.]

## Limits and next steps

[Known risks and measured bottlenecks. What would change for a larger or regulated product?]
