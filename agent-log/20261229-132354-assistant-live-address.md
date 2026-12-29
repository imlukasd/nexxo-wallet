<!-- nexxo-fp: a225a4b9 -->
# RELEASE-002 | the address for an AI assistant on the live wallet

Tool: Claude Code
Model: claude-opus-5-6
Task: The candidate saw localhost as the address for an AI assistant and asked to correct it before the deploy.

Found: the address is not fixed in the code. The server returns its own origin plus `/mcp`, so a local wallet shows localhost and the live one shows WALLET_ORIGIN. PREP and AGENT tests already compare the address with the origin. Two things were missing:
- `docs/local-development.md` named only localhost. Corrected here: both addresses are listed and the examples use the live one.
- On Railway neither `nexxo-wallet` nor `jobs` has WALLET_AGENT_PASSWORD. Without it the live wallet has no `/mcp` and the page says that connections are not available. Not changed yet, because it needs the candidate's permission. Only variable names were read, no values.

Checked: read-only look at the Railway configuration and domain. The document change was read again. No test ran, because no code changed. No request went to the live wallet.
