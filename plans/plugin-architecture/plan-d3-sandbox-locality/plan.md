---
title: "Plan D3: sandbox, confinement and verified locality"
status: pending
goal: "Every third-party process runs confined by a deny-by-default sandbox on macOS and Linux; LocalVerified comes only from a kernel probe of that exact sandbox; images' private-turn trust moves from assertion to verification (after sign-off); a third-party voter goes from shadow to live for one workspace and never sees a private turn."
created: 2026-12-08
mode: default
tdd: true
---

# Plan D3: sandbox, confinement and verified locality

## Goal
Every third-party process runs confined: it cannot read the user's home or the router home, write the trust records, start processes outside its sandbox, or reach the session bus. `LocalVerified` comes only from a kernel probe of the exact sandbox a process runs in. Images' private-turn trust moves from assertion to verification, after the user signs off on what macOS verification means. A third-party voter goes from shadow to live for one workspace and never sees a private turn: the Plan D exit.

## Approach
Entry: D2 Phase 3 (process host). The router re-executes itself as a shim (`__sandbox-exec`) that runs **outside** any profile, checks inherited descriptors, applies the platform rules, sets limits last and `exec`s the target:
- **macOS:** the shim `exec`s `/usr/bin/sandbox-exec -p <profile> <target>`. The kernel composes the whole profile: `(deny default)`, reads and writes from an allow list, `process-exec` only for the target, interpreter and router binary, a short `mach-lookup` allow list, and explicit denies for `lsopen`, `appleevent-send` and signals to other processes. Network is allowed only when the spec does not set `DenyNetwork`.
- **Linux:** Landlock for files and exec (scoped signals and abstract sockets at ABI 6), then `PR_SET_NO_NEW_PRIVS` and a seccomp filter on **every** sandboxed process. It always denies `socket(AF_UNIX)`, `ptrace`, `process_vm_*`, `pidfd_getfd`, `kcmp` and `io_uring_*`; with `DenyNetwork` it denies every socket family. No user namespaces: Ubuntu 24.04 restricts them.
- **Elsewhere:** no confinement, so no third-party plugin starts (fail closed).

Every profile allows the exact router binary (on a real install, under `<home>/bin/`), so the probe runs under the target's own profile bytes. It tries sockets, `pidfd_getfd`, `ptrace`, and on macOS `open` and `launchctl`; mach services are checked statically against the composed profile, because the `CGO_ENABLED=0` probe cannot call `bootstrap_look_up`. Plans: D1 `../plan-d1-shadow-mode/plan.md`, D2 `../plan-d2-process-host/plan.md`, D4 `../plan-d4-language-sdks/plan.md`.

## Success Criteria
- [ ] A confined plugin cannot read a marker in a fake `$HOME` or `<home>/.env`, write a trust record, spawn through `open` or `launchctl`, or open an `AF_UNIX` socket, on `ubuntu-latest` and `macos-latest`.
- [ ] Tests launch from a router binary copied under the test's router home, as a real install has it.
- [ ] No entry, manifest or `cmd` code can make a plugin `LocalVerified` without a `Verification` from `sandbox.Verify` for that plugin ID.
- [ ] With an images worker unverified, a private image turn blocks; the C2 characterization files are unchanged.
- [ ] A third-party voter is shadow, then live in workspace A only, back to shadow after an upgrade, and gets no frame on a private turn.

## Definition of Done
- test_suite_passes: make -C ~/GitHub/ryanhelms/harness-router test test-sandbox
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestConfined' ./internal/kernel/process) && grep -q -- '--- PASS: TestConfinedCannotReadUserHome' <<<"$out" && grep -q -- '--- PASS: TestConfinedCannotWriteTrustRecords' <<<"$out"
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestVerify' ./internal/kernel/sandbox) && grep -q -- '--- PASS: TestVerifyDeniesEgress' <<<"$out" && grep -q -- '--- PASS: TestVerifyFailsOpenProfile' <<<"$out"
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestThirdPartyVoterExit$' ./cmd/harness-router) && grep -q -- '--- PASS: TestThirdPartyVoterExit' <<<"$out"
- shell: cd ~/GitHub/ryanhelms/harness-router && git diff --quiet e52e643 -- cmd/harness-router/images_characterization_test.go cmd/harness-router/images_cli_characterization_test.go

## Test Seams
Every `go` command, in CI and in each `TestMain` build, runs with `GOWORK=off` and `-mod=readonly` (and `CGO_ENABLED=0` for builds): `vendor/` has no `modules.txt`. Every Verify greps for named passing tests and ends with `make test`.
- `TestMain` in `sandbox`, `process`, `cmd`, `install` and `conformance` calls `sandbox.MaybeRunShim()` first - Linux or macOS; Windows is compile-only
- `make test-sandbox` - the sandbox-facing tests; runs on `ubuntu-latest` (`CI=true`, no skips) and `macos-latest`
- `sandboxtest.Verified` - a verification for test fixtures; refused outside `go test` - none

## Out of Scope
- Windows AppContainer or Job objects: no third-party plugin runs on Windows in D.
- Giving `LocalVerified` third-party plugins private data: refused by D1 Phase 1, whatever the sandbox says.

## Dependencies needing approval
None. `golang.org/x/sys/unix` is already a direct requirement at v0.31.0 and has the seccomp, `prctl` and Landlock symbols needed. Do not bump it; a bump is its own ask-first change.

## Phases

| # | Phase | Status | Depends on | Effort |
|---|---|---|---|---|
| 1 | [add-sandbox-launcher](phase-01-add-sandbox-launcher.md) | pending | - | 2d |
| 2 | [add-landlock](phase-02-add-landlock.md) | pending | 1 | 1d |
| 3 | [wire-sandbox-shim](phase-03-wire-sandbox-shim.md) | pending | 2, D2-3 | 4h |
| 4 | [confine-plugin-processes](phase-04-confine-plugin-processes.md) | pending | 3 | 1d |
| 5 | [add-sandbox-verification](phase-05-add-sandbox-verification.md) | pending | 3 | 1d |
| 6 | [derive-locality-from-verification](phase-06-derive-locality-from-verification.md) | pending | 4, 5 | 1d |
| 7 | [ban-plugin-escape-imports](phase-07-ban-plugin-escape-imports.md) | pending | 5, C2-8 | 1d |
| 8 | [inject-images-file-helper](phase-08-inject-images-file-helper.md) | pending | 7, C2-14 | 1d |
| 9 | [route-images-workers-through-launcher](phase-09-route-images-workers-through-launcher.md) | pending | 8 | 1d |
| 10 | [retire-worker-sb-files](phase-10-retire-worker-sb-files.md) | pending | 9 | 4h |
| 11 | [verify-images-locality](phase-11-verify-images-locality.md) (sign-off first) | pending | 6, 10 | 1d |
| 12 | [prove-third-party-voter](phase-12-prove-third-party-voter.md) | pending | 6, D1-11, D2-10 | 1d |

Waves (no shared files within a wave): {1} → {2} → {3} → {4, 5} → {6, 7} → {8, 12} → {9} → {10} → {11}. Across plans, D2 Phases 4 and 9, D3 Phases 4 and 6 and D3 Phase 11 edit `process/host.go` or `loader.go`: never run them at the same time.

## Constraints
- `GOWORK=off`, `-mod=readonly`, `CGO_ENABLED=0`, Go 1.27.3; six release targets still build. No new dependencies.
- Never weaken the probe, a profile or a fail-closed path to make a test pass; never widen the read list for one plugin.

## Risks
- `sandbox-exec` is deprecated by Apple → the probe fails closed if it stops working; images' private turns then block.
- macOS verification cannot cover every mach service → deny-by-default with a short allow list, and an open decision (sign-off before Phase 11).

## References
- Design: `design/plugin-architecture.md` (Enforcement 4 and 6) · `internal/sessions/confinement.go`, `scripts/ming-sandbox.py`, `scripts/ensure-binary.sh` · `../decisions.md`
