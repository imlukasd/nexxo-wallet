<!-- nexxo-fp: 9b7714a5 -->
# RELEASE-002 | The hidden balance and the corner card on the live link

Tool: Claude Code
Model: claude-opus-5-6
Task: Deploy 18466ba on Railway. The candidate asked for commit, push and deployment once every local test was green.
Files: this log.
Status: Live since 2026-12-29 16:37 UTC, revision 18466badbf5508c7acfff6da669699ceaa9e2c83. RELEASE-002 stays in progress.

Only the app service was replaced and pinned to the revision. Nothing changed in the server, the migrations or the deploy files since 007b811. The jobs service and the database were not touched. The first call to Railway lost its connection. The list of deployments showed that it had done nothing, so it was sent again.

| Check on the live link | Result |
|---|---|
| /readyz during the change | 200 on all four requests, about eight seconds apart |
| Script and styles | Contain the renamed mask and the card |
| /mcp without a token | 401 |

## Remaining gaps

- The deployment did not wait for CI on this revision. Its result was not known.
- The page was not opened with an account on the live link, and no transfer ran on this revision.
