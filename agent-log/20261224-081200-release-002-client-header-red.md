<!-- nexxo-fp: fe1f9689 -->
# RELEASE-002 | Red checkpoint for clients behind Railway

Tool: Claude Code
Model: claude-opus-5-6
Task: Measure how the chosen host reports a client, then write failing tests for limits that follow that client.
Files: internal/edge/realip_test.go, internal/auth/realip_test.go, cmd/wallet/realip_test.go, scripts/ops001/tls.sh, internal/edge/client.go (placeholder), internal/auth/service.go (unused field), tasks.json and this log.
Status: Red observed on bd7d400b2277d16e609c84c8167fefadfe1eab29 plus these files. The candidate approved these tests and their local commit on 2026-12-24.

## Decisions

On 2026-12-24 the candidate chose Railway for its free plan, waived a separate brief, approved a temporary header probe and started /execute RELEASE-002 after reading the proposed change. The board scope grows from README.md to the server paths above, and the task now needs a human review because it touches sign-in limits. No commit, push or release is authorized.

## Measured on Railway

A temporary service, header-probe, returned a caller's own connection and address headers. About 40 light requests came from one network, and the candidate opened it once from there and once through a VPN.

| Observation | Result |
|---|---|
| Peer | Always inside 100.64.0.0/10, a new address for most connections |
| X-Real-IP | The caller's address in every request. Eight kinds of forged or damaged address headers did not change it |
| X-Forwarded-For | The caller, then one hop of the host. Forged values were dropped |
| That hop | Two unrelated ranges, one for the Singapore edge and one for Hong Kong |

The current resolver takes the first untrusted address from the right, so it would limit the hop instead of the client. Listing the hop ranges would work only for the edges measured. Railway documents X-Real-IP as the client address. It does not promise the peer range.

## Red

WSL Ubuntu-24.04, offline Go. gofmt and go vet were clean. `go test -count=1 -v ./internal/edge ./internal/auth ./cmd/wallet` exited 1 and only new cases failed.

| Case | Assertion that failed |
|---|---|
| PROXY-07 | 14 of 15 cases. The resolver returned the hop, a forged value or no address. The untrusted peer passes by design |
| PROXY-08 | Another client through the same hop got 429 instead of 400, for login and signup |
| PROXY-09 | Six of eight unresolved requests got 400 instead of 503. The two untrusted peers pass by design |
| PROXY-10 | Four unsafe settings did not stop the process. The missing range and the supported header pass by design |
| PROXY-11 | `sh scripts/ops001/tls.sh` exited 1 after four passes: real client B got 429 instead of 400 |

Each test stops at its first failure, so the forged header at an exhausted limit, the log checks and the missing header in PROXY-11 are unexercised.

## Test digests, SHA-256

- internal/edge/realip_test.go cd212addab49681d10435a27ff3d38910f7fd7e9f93bddb97e499a9ac3d34f41
- internal/auth/realip_test.go 6817da6f44192be273bad4375d055761c524dd5524fd301ddbf892dd569b621f
- cmd/wallet/realip_test.go 6dca8a80bcec1331f9fa2afff03f764b032d49bbbbc054f56bfa4b42c51d1e03
- scripts/ops001/tls.sh 91204f85b1a54a70b8f0cb3d50308c56463e8e69687da45a9f2cddfb052d8855

No existing assertion was changed. tls.sh gains one setting, empty until the new block.

## Open

Implementation, mutation controls, independent review, documents and every affected group on the final revision.
