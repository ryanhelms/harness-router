---
title: "Plan D3: sandbox-verified locality"
status: pending
goal: "LocalVerified comes only from a kernel probe of the exact sandbox a process runs in, on macOS and Linux; images' private-turn trust moves from assertion to verification; a sandboxed third-party voter goes from shadow to live for one workspace and never sees a private turn."
created: 2026-12-08
mode: default
tdd: true
---

# Plan D3: sandbox-verified locality

## Goal
`LocalVerified` comes only from a kernel probe of the exact sandbox a process runs in, never from a manifest or a loader entry. Images' private-turn trust moves from assertion to verification. A sandboxed third-party voter goes from shadow to live for one workspace and never sees a private turn: the Plan D exit.

## Approach
Entry: D2 Phase 6 (the launcher) for Phase 1; D2 Phase 3 for Phase 2; C2 Phases 8 and 14 for Phases 3–4; D1 and D2 for Phase 6. D2 Phases 6–7 already run every third-party process through one launcher: the router re-executes itself as a shim (`__sandbox-exec`) that applies limits and file confinement, then `exec`s the target. D2 Phase 6 also builds the network deny; D3 verifies it and derives locality from the result:
- **macOS:** `/usr/bin/sandbox-exec -p <profile>`, where the kernel appends `(deny network*)` as the last rule of any profile, as images uses today.
- **Linux:** the shim sets `PR_SET_NO_NEW_PRIVS`, then a seccomp filter (with `TSYNC`) that denies `socket(2)` for every address family and `io_uring_*`, checks the architecture and refuses x32 system calls. No user namespaces: Ubuntu 24.04, as on GitHub Actions, restricts them for unprivileged users. Landlock's network rules cover only TCP.
- **Windows and any architecture without a filter:** no sandbox, so `network` (fail closed).

Verification runs a probe through the same launcher, with the same profile bytes. The probe tries TCP over IPv4 and IPv6, UDP and a Unix socket against listeners the kernel holds. It passes only if every attempt is denied and no listener sees a byte. Plans: D1 `../plan-d1-shadow-mode/plan.md`, D2 `../plan-d2-process-host/plan.md`, D4 `../plan-d4-language-sdks/plan.md`.

## Success Criteria
- [ ] The probe passes on Linux CI (`ubuntu-latest`) and macOS (dev and a new `macos-latest` CI job); a deliberately broken profile fails it.
- [ ] No entry, manifest or `cmd` code can make a plugin `LocalVerified` without a verification value from `sandbox.Verify`.
- [ ] With the images worker unverified, a private image turn blocks; the C2 characterization files are unchanged.
- [ ] A sandboxed third-party voter is shadow, then live in workspace A only; it gets no frame on a private turn.

## Definition of Done
- test_suite_passes: make -C ~/GitHub/ryanhelms/harness-router test
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestVerify' ./internal/kernel/sandbox) && grep -q -- '--- PASS: TestVerifyDeniesNetwork' <<<"$out" && grep -q -- '--- PASS: TestVerifyFailsOpenProfile' <<<"$out"
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestThirdPartyVoterExit$' ./cmd/harness-router) && grep -q -- '--- PASS: TestThirdPartyVoterExit' <<<"$out"
- shell: cd ~/GitHub/ryanhelms/harness-router && git diff --quiet e52e643 -- cmd/harness-router/images_characterization_test.go cmd/harness-router/images_cli_characterization_test.go

## Test Seams
Every command runs in `~/GitHub/ryanhelms/harness-router` with `GOWORK=off` and `-mod=readonly`. Every Verify greps for named passing tests and ends with `make test`.
- `go test ./internal/kernel/sandbox` - `TestMain` dispatches `__sandbox-exec` and `__sandbox-probe`, because `os.Executable()` is the test binary - Linux or macOS; Windows is compile-only
- `internal/kernel/sandbox/sandboxtest` - a verification value for test fixtures; only `_test.go` files may import it - none

## Out of Scope
- The file confinement itself: D2 Phase 7. Locality here means the network only, as the design's rule asks.
- Windows AppContainer or Job objects: Windows plugins load as `network`.
- Giving `LocalVerified` third-party plugins private data: refused by D1 Phase 1, whatever the sandbox says.

## Dependencies needing approval
None. `golang.org/x/sys/unix` is already a direct requirement at v0.31.0 and has the seccomp and `prctl` symbols needed. Do not bump it; a bump is its own ask-first change.

## Phases

| # | Phase | Status | Depends on | Effort |
|---|---|---|---|---|
| 1 | [add-sandbox-verification](phase-01-add-sandbox-verification.md) | pending | D2-6 | 1d |
| 2 | [derive-locality-from-verification](phase-02-derive-locality-from-verification.md) | pending | 1, D2-7 | 1d |
| 3 | [add-sandbox-test-double](phase-03-add-sandbox-test-double.md) | pending | 1, C2-8 | 4h |
| 4 | [route-images-workers-through-launcher](phase-04-route-images-workers-through-launcher.md) | pending | 3, C2-14 | 1d |
| 5 | [verify-images-locality](phase-05-verify-images-locality.md) | pending | 2, 4 | 1d |
| 6 | [prove-third-party-voter](phase-06-prove-third-party-voter.md) | pending | 2, D1-8, D2-11 | 1d |

Parallel waves (no shared files within a wave): {1} → {2, 3} → {4, 6} → {5}. Phase 5 follows 4 because both edit `plugins_images.go`.

## Constraints
- `GOWORK=off`, `-mod=readonly`, `CGO_ENABLED=0`, Go 1.27.3; six release targets still build. No new dependencies.
- Never weaken the probe or a fail-closed path to make a test pass (`../decisions.md`, agent boundaries).

## Risks
- `sandbox-exec` is deprecated by Apple → the probe fails closed if it stops working; the kernel then treats images' workers as `network`, and private image turns block.
- A runtime (Node, Python) needs `socket(2)` at start → it then fails under the filter and is quarantined; D4's examples run under the sandbox in CI to catch this.

## References
- Design: `design/plugin-architecture.md` (Enforcement 4 and 6) · `internal/sessions/confinement.go`, `internal/plugins/private/images/media/worker.go` · `../decisions.md`
