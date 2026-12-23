<!-- nexxo-fp: b514b006 -->
# Security model

## Trust boundaries

Treat every browser field as untrusted, including the expected actor and request key. Identity originates in a valid server session. The receipt is scoped to the sender. Both participants can read their own corresponding history items. An unrelated user must see neither. Verify with AUTH-01 through AUTH-03 in [invariants and tests](invariants-and-tests.md). Refuse to boot the live service with demo credentials, insecure cookies, a missing origin or an owner connection.

| Threat | Control to test | Residual risk |
|---|---|---|
| Cross-tab identity change | Session check plus expected actor, isolate pending state | In-flight authorized requests may finish |
| Password guessing or resource exhaustion | Same external error, dummy work, bounded hashing and request limits | Single-instance limits reset on restart |
| Leaked database connection | Separate roles, no direct balance writer, short-lived operational access | A compromised server can still impersonate a sender to the DB |
| Script injection or forged request | Escaped text, CSP, exact origin and custom header | An injected same-origin script can act with the session |
| Demo abuse | Clear demo labeling, signup throttling, limited resources | New accounts create unlimited simulated value in aggregate |

## Authentication decision

Use a handle and password for a self-contained demo. No inbox, phone or third-party identity service is needed. The cost is responsibility for password security and no verified recovery channel. There is no password reset or MFA in v1. With more time, evaluate passkeys, recovery, breached-password screening, session management across devices and step-up verification. Do not market this exercise as safe for real money.

## Implementation checks



1. For new passwords support 15–128 Unicode code points after NFC normalization. Apply the same normalization on login. Allow spaces, paste and password managers. No trimming, silent truncation or arbitrary complexity rules. Tell users to use a unique demo passphrase. State honestly whether common-password screening is implemented. No claim of full NIST compliance.
2. Use a maintained Argon2id implementation. Start at 19 MiB, t=2, p=1, 16 random salt bytes per password, 32-byte output. Store algorithm, version, parameters, salt and hash in PHC form. Bound decoded parameters before allocation. Compare fixed-length hashes in constant time. Use a dummy hash on absent handle and the same external failure. Limit concurrent hashes based on measured memory and latency. Hash before opening a database transaction.
3. Generate opaque 32-byte CSPRNG tokens. Store only SHA-256(token), user ID and absolute expiry (12 h). High-entropy tokens have different guessing risk from passwords. Rotate on successful auth, revoke replaced session where present, expire server-side, clear cookie with matching attributes on logout. Requests already authorized may finish. Never store bearer material in JS storage. Verify that old cookies fail after logout.
4. Live cookie `__Host-wallet`, Secure, HttpOnly, SameSite=Lax, Path=/, no Domain, Max-Age 43200. Local-only HTTP on localhost uses `wallet_dev` without Secure. Reject insecure live config at boot. TLS at trusted ingress. No reliance on arbitrary forwarded headers. CSP default-src 'self', object-src 'none', base-uri 'none', frame-ancestors 'none', form-action 'self'. Use external same-origin bundles, escaped text and no raw HTML from users. SameSite supplements explicit origin and header validation.
5. Limits per single instance, subject to measurement. A client network is an IPv4 address or an IPv6 /64. Locally it belongs to the immediate peer. In live mode it is the first untrusted hop from the right of X-Forwarded-For, read only from peers in WALLET_TRUSTED_PROXIES. Signup and login answer 503 when that address cannot be established. Signup 10/min per client network. Login 30/min per client network, 10 attempts/min per handle and client network, and 100 attempts/min per handle across all networks in a fixed one-minute window (up to 200 across a boundary, about 144,000 a day; a rate bound, not a limit on consecutive failures). Login attempts are reserved before hashing. A successful sign-in clears its handle and network window and returns one per-handle attempt; an attempt rejected by the per-handle limit returns its per-network attempt. Attempts from fewer than about 10 other networks within a minute cannot lock out the network the owner signs in from; more networks can. This holds behind a proxy only while the configured ranges contain nothing but the ingress. Sends 20/min per actor. Bound each limiter at 100,000 keys (about 11.5 MiB of heap each), expire its state and fail closed for new keys when full rather than evicting live windows. Residual: one IPv6 host can fill any auth limiter and deny every key not already tracked. Two /48s fill a per-network limiter with empty requests, and about 3,334 /64s fill the handle limiters. While the attack continues, Retry-After points at a sweep that frees nothing. Trust client IP headers only from a configured ingress. People behind one shared IPv4 address, such as an office or a mobile carrier, share its limits, and one of them can use up the attempts for a handle there. The demo accepts this. A restart clears in-memory counters. Test invalid sessions and both auth endpoints separately from money races.
6. No request bodies, plaintext credentials, raw cookie headers, DSNs, receipt keys or real personal data in logs, agent prompts, videos or CI. Use allowlisted route, status, latency and server-generated request ID. Keep owner secrets out of the runtime process. Treat handles and transfer data as private. A handle lookup via send can reveal existence. Document this trade-off.


## Resource and session checks

Use one bounded hash budget across registration, login and dummy verification. Bound wait times and reject overload with 429 and Retry-After. Allowlist the PHC version, cost, salt and output sizes before calling the KDF. For example 32 simultaneous 19 MiB operations request 608 MiB before the service’s other memory; measured peak RSS with default GC settings was about 29–38 MiB per concurrent hash, so plan for roughly 1.0–1.2 GiB. Measure actual peak RSS, concurrent latency and throttling under the intended container limit. Reserve headroom and retest after cost changes. Keep hash work outside database transactions.

On duplicate session cookies treat identity as ambiguous. Protected requests return 401. For auth POSTs accepting no session, reject duplicate session cookies with 400. Test NFC equivalents, rotation, logout failure, old token replay, expiry and shared-cookie tab transitions. An unavailable revocation store cannot be reported as successful logout. Filter sensitive identifiers from traces, error collectors and ingress logs as well as app logs.

## Evidence before sharing

Use synthetic credentials and distinct cookie jars. Record flags, outcomes and counts. Remove tokens, hashes, raw headers and connection strings from shared evidence. Confirm no untrusted branch receives deployment credentials. If a secret escapes, revoke and rotate it before any further deploy. Escalate to the owner and preserve a redacted incident record.
