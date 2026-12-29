<!-- nexxo-fp: 45e9edb3 -->
# RELEASE-002 | Batches and the AI assistant on the live link

Tool: Claude Code
Model: claude-opus-5-6
Task: Back up the live database, deploy the current main on Railway and turn on the assistant address there.
Files: this log. The address in docs/local-development.md was corrected in 9937600.
Status: Live since 2026-12-29 13:55 UTC, revision 356069ba1320373db18aed7ae3d3a5a5c87bc4b9. RELEASE-002 stays in progress, see the gaps.

The candidate reported that CI was green and approved the deployment and the steps below. The agent did not see the CI result itself.

## Backup and rehearsal

Railway offers volume backups only on its Pro plan. `backup.sh` ran inside the database container over SSH instead, with a temporary key that the candidate approved. The key was removed right afterwards and access was refused again. The host key of Railway was accepted on first use, because no published fingerprint was found. The file stays outside the repository.

| Check | Result |
|---|---|
| SHA-256 of the backup in the container and after the download | Equal |
| Restore into an offline throwaway database, scripts of 6831b75 | Complete, ledger check without a fault |
| Users, accounts, sum of balances, decisions and PINs against live | Equal: 16, 17, 16,000,000, 99 and 2 |
| Migrations 011 to 016 on that copy, then again | Applied, then nothing to do. Ledger check without a fault, same counts |

## Deployment

WALLET_AGENT_PASSWORD is a new random value on `jobs`. `nexxo-wallet` refers to it. It was not printed. The jobs service ran first, then the app was replaced. Both are pinned to the revision. The database service was not touched.

| Check | Result |
|---|---|
| Migrations 011 to 016 on live | Applied, schema version 16 |
| Ledger check after them | No fault |
| /readyz during the change | 200 on all six requests, about seven seconds apart |
| /mcp without a token | 401 that points to the live metadata |
| OAuth metadata | Resource `https://nexxo-wallet-production.up.railway.app/mcp`, all addresses on the live origin |

## Remaining gaps

- No assistant has connected to the live wallet yet, neither by sign-in nor with a token.
- The page was not opened with an account, so the address shown there was not seen on live.
- No transfer or batch ran on this live revision.
- The gaps of the earlier live logs that are not named here are still open.
