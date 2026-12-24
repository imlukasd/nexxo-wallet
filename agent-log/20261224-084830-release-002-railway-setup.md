<!-- nexxo-fp: 60f04164 -->
# RELEASE-002 | Files to run the wallet on Railway

Tool: Claude Code
Model: claude-opus-5-6
Task: Prepare the smallest setup that runs the wallet and its database on Railway's free plan, and rehearse it locally.
Files: deploy/railway/{db.Dockerfile,db.sh,jobs.sh,pg_hba.conf}, .dockerignore, README.md, docs/local-development.md, tasks.json and this log.
Status: Rehearsed on 3c552c2 plus the files above. On 2026-12-24 the candidate asked for a minimal setup, then approved this commit, its push to main and the deployment. Nothing ran on Railway when this log was written.

## Decisions

- Three services: the database, one-shot jobs and the app. The first two share an image, because the plan allows three services.
- The database makes its own key and certificate on its volume. The app keeps verify-full, and its code did not change. The generator is the one in the Go source tree, because the PostgreSQL image has no openssl.
- Every network login needs TLS and a password. WAL and buffers are small, because the volume has 0.5 GB.
- Left out on purpose: scheduled ledger checks, alerts and automatic backups. README and the guide say so.

## Rehearsal

WSL Ubuntu-24.04, Docker 29.9.2, simulated VND, random passwords, 512 MB memory limit per container, the private name db.railway.internal. A script outside the repository started the three services with the variables of the guide.

| Check | Result |
|---|---|
| Jobs, first run and repeated | exit 0, schema version 8, ledger clean |
| wallet_app with verify-full | Connected. Refused with another host name and without TLS |
| Live app, two signups, one send of 120,000 | 201, balances 880,000 and 1,120,000 |
| App and database containers replaced, same volume | Same certificate and balances, sign-in works |
| Ledger check with data | exit 0, no fault |
| Log of the database | Contains the certificate, not the key |
| Size | Volume 63 MB with 32 MB of WAL. About 23 MB of memory for each of the two |

The first run failed at the build, because .dockerignore hid the new directory.

## Remaining gaps

- Everything on Railway: the volume, the private name, the peer range, separate limits for two networks and forged headers.
- The certificate is valid for one year. Nothing renews it.
- No independent review covered these files. They change no Go code, permission or migration.
