# Harness Router 0.1.0 verification

The live inference checks ran on an Apple M5 Max with 128 GiB unified memory. The router connected directly to the on-device Ollama engine running Qwen2.5 1.5B. Deterministic HTTP fixtures exercised provider errors and wire-format edge cases without cloud credentials.

| Gate | Executed checks |
| --- | --- |
| 1. Performance and cross-build | Timed canonical IR plus Stage A, compared direct and proxied SSE at 50 simultaneous streams, measured fresh-process startup and OS RSS, and compiled six release binaries with cgo disabled. See measurements below. |
| 2. Singleton, host and service | Tested cross-process exclusion, cross-home discovery, signed health challenges, stale runtime recovery, repeated restarts, loopback binding and invalid Host rejection. Validated generated service files, including launchd plist lint and Linux systemd unit verification. |
| 3. Streaming and token counting | Compared native SSE bytes and Content-Type for Messages, Responses, Chat Completions and Gemini. Sent streamed and non-streamed prompts through all four protocols to Ollama. Verified a token-count request including tool schemas. |
| 4. Tool-loop stickiness | Exercised Anthropic tool results, Responses function outputs, Chat tool messages and Gemini function responses. Verified that continuations skip classification and prefer the recorded backend. |
| 5. Cross-provider handoff | Tested signed reasoning removal, tool call/result pairing, explicit provider changes, scoped response IDs, and all 16 source/target streaming protocol combinations. A live Ollama follow-up recovered the previous turn through its response ID. |
| 6. Capability filtering and failover | A mock upstream returned HTTP 429. The gateway skipped an incompatible backend and completed the request on the compatible fallback. Separate disconnect tests verified retry before the first byte and no retry after a committed stream. |
| 7. Decision timeout | A stalled decision endpoint triggered the 1,500 ms deadline and the coding request completed on the default backend within two seconds. Invalid JSON and low-confidence handling are covered by router tests. |
| 8. Privacy | Private paths, inline tags, credentials, external resources and retained private history were tested against instrumented local and remote backends. Private classification and fallback remained local. Private Ollama calls check the installed model manifest. |
| 9. Live calibration | The 15-case suite executed the routing pipeline against the local classifier. CLI dry runs and an HTTP call counter verified that `test-route` does not invoke an upstream coding model. |
| 10. Dashboard | Tested combined filters against SQLite metrics and live SSE. In a browser, selecting `/tmp/org` included the two child repos and excluded the sibling tree. Checked exact selection, Windows drive and UNC parents, expanded metadata, persisted filters, and full-window charts beyond the 200-row table limit. Verified automatic asset reload with the session and filter retained. |
| 11. Plugin and adapters | Validated native manifests, skill frontmatter, the bundled bootstrap, pinned HTTPS bootstrap, hash-mismatch handling, external vendoring and standalone skill installation. Exercised attach, doctor, detach and native inference for the four detected harnesses in isolated profiles. |

## Measurements

| Check | Measured result | Budget |
| --- | --- | --- |
| Stage A including canonical IR, macOS arm64 | 13.54 µs median for a 2,691-byte request. The smaller Go benchmark averaged 9.83 µs. | 500 µs |
| Added time to first token, 50 concurrent SSE streams | macOS arm64 added 0.365 ms P50 and 0.656 ms P95. Linux arm64 added 0.391 ms P50 and 1.310 ms P95. | 2 ms |
| Cold executable start, Linux arm64 | 9.22 ms median, range 4.02–10.89 ms across nine launches. Each started with zero of 2,881 executable pages resident. | 20 ms |
| Peak observed idle RSS | 10.63 MB on Linux arm64 and 19.32 MB on macOS arm64 | 20 MB |
| Live decision evaluation, local Qwen2.5 1.5B | 15/15 correct, 100% valid classifier output, 114.82 ms P50, 126.01 ms P95, zero remote calls on private inputs | ≥85% correct, 100% valid, 1,500 ms timeout, zero private egress |

On macOS, post-assessment launches ranged from 11.87 to 19.72 ms. The first launch of a newly built binary took approximately 514 ms including the one-time OS executable assessment. Bootstrap triggers that assessment during installation.

Claude Fable 5 used the Frontend Design and Hallmark skills to produce the dashboard and its development reload client. The frontend runs locally without a build step or CDN.

## Reproduce

Run in the plugin source directory. The optional live checks require an installed `qwen2.5:1.5b` and a direct loopback Ollama URL. Set `HARNESS_ROUTER_TEST_NATIVE_CLI=1` to include the installed-harness integration. Those tests use temporary profiles.

```sh
go test -race ./...
go test -bench=. ./...
HARNESS_ROUTER_LIVE_DECISION_URL=http://127.0.0.1:11435 go test -count=1 -v ./internal/router ./internal/ingress
make dist
make check-release
```

The cold-start probe requires a host where the machine singleton is available. On Linux, it evicts and checks executable pages before each measured launch. macOS can spend additional time assessing a newly built executable on its first use. Bootstrap performs a version check as part of installation. Windows releases were cross-compiled and checked for executable format and checksums. Windows service registration was validated from its generated task definition.

```sh
python3 scripts/measure-process.py bin/linux-arm64/harness-router --cold-executable
```
