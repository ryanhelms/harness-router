---
title: "Plan D2: the process host, install and revocation"
status: pending
goal: "A third-party voter installs from a pinned archive, runs as a separate, file-confined process over JSON-RPC on stdio with limits and a restart budget, and loads in shadow mode with only the grants the user gave; revoked pins never load."
created: 2026-12-08
mode: default
tdd: true
---

# Plan D2: the process host, install and revocation

## Goal
A third-party voter installs from a pinned archive, runs as a separate, file-confined process over JSON-RPC 2.0 on stdio with limits and a restart budget, and loads in shadow mode with only the grants the user gave. Revoked pins never load.

## Approach
Entry: D1 Phases 1–3 (private gate, `voter.v1`, host adapter); D1 Phase 8 for Phase 10 here. Design phase 7, host half. One JSON-RPC codec in `sdk/go/rpc` serves both sides: the kernel's process host and the plugin's `serve.Run`. Every process plugin loads at the third-party tier: until a release key exists, private sidecars are pinned like third-party plugins (no `plugin sign`). In D a process plugin may contribute only `voter.v1`. Install snapshots the registration, so `Register` starts nothing and the process starts on its first call. Every plugin process starts through one launcher (a re-executed router shim) that sets memory and CPU limits and confines its files, so it cannot rewrite its own trust records or read the router token. Locality is `network` throughout D2; Plan D3 adds and verifies the network deny. Plans: D1 `../plan-d1-shadow-mode/plan.md`, D3 `../plan-d3-sandbox-locality/plan.md`, D4 `../plan-d4-language-sdks/plan.md`.

## Success Criteria
- [ ] All existing race and acceptance tests pass unchanged.
- [ ] A call that carries a label the plugin lacks never writes a byte to its stdin; frames over the size limit are refused both ways.
- [ ] A pin mismatch, a revoked pin or a changed registration stops the plugin from loading.
- [ ] A plugin process cannot write `rollout.json`, `installed.json` or a verify receipt, or read the router home; where confinement is unavailable, no third-party plugin starts.
- [ ] A third-party entry that the process host did not build is refused by the loader.

## Definition of Done
- test_suite_passes: make -C ~/GitHub/ryanhelms/harness-router test
- cmd_exits_zero: cd ~/GitHub/ryanhelms/harness-router/sdk/go && GOWORK=off go test -mod=readonly -race ./rpc/... ./serve/...
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestProcess' ./internal/kernel/process) && grep -q -- '--- PASS: TestProcessLabelDeniedWritesNothing' <<<"$out" && grep -q -- '--- PASS: TestProcessFrameLimit' <<<"$out"
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestInstalled' ./cmd/harness-router) && grep -q -- '--- PASS: TestInstalledVoterLoadsInShadow' <<<"$out" && grep -q -- '--- PASS: TestInstalledRevokedPinRefused' <<<"$out"
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestConfine' ./internal/kernel/sandbox ./internal/kernel/process) && grep -q -- '--- PASS: TestConfinedCannotWriteTrustRecords' <<<"$out" && grep -q -- '--- PASS: TestConfinedCannotReadRouterHome' <<<"$out"

## Test Seams
Every command runs in `~/GitHub/ryanhelms/harness-router` with `GOWORK=off` and `-mod=readonly`. Every Verify greps for named passing tests and ends with `make test`.
- `internal/kernel/process/processtest` - runs a Go plugin through `serve` over in-memory pipes: the real protocol without `exec` - none
- `go test ./internal/kernel/process` - `TestMain` builds `sdk/examples/go/keyword-voter` into a temp directory - Go toolchain only
- `go test ./cmd/harness-router -run Installed` - temp `HARNESS_ROUTER_HOME` - none

## Out of Scope
- The network deny and verified locality (D3). TypeScript, Python and `plugin conformance -- <cmd>` (D4).
- `plugin sign`, release-key verification, SBOM and provenance in `pack`: they need the release key and new tooling. `plugin new` and `plugin dev`: Plan E.
- `host.workspace` over the protocol: `voter.v1` carries no path, so no D plugin needs it. Process `ui.panel`, `operation` or `generate` contributions, and the remote panel asset fetch: Plan E.

## Dependencies needing approval
None. The standard library, plus `golang.org/x/sys/unix` (already a direct requirement at v0.31.0: seccomp, Landlock and `rlimit` symbols). Do not bump it.

## Phases

| # | Phase | Status | Depends on | Effort |
|---|---|---|---|---|
| 1 | [add-rpc-codec](phase-01-add-rpc-codec.md) | pending | - | 1d |
| 2 | [add-go-serve-runtime](phase-02-add-go-serve-runtime.md) | pending | 1, D1-2 | 1d |
| 3 | [add-process-host](phase-03-add-process-host.md) | pending | 2, D1-3 | 2d |
| 4 | [add-restart-budget](phase-04-add-restart-budget.md) | pending | 3 | 4h |
| 5 | [add-revocation-list](phase-05-add-revocation-list.md) | pending | - | 4h |
| 6 | [add-sandbox-launcher](phase-06-add-sandbox-launcher.md) | pending | - | 2d |
| 7 | [confine-plugin-files](phase-07-confine-plugin-files.md) | pending | 3, 6 | 2d |
| 8 | [add-plugin-validate-and-pack](phase-08-add-plugin-validate-and-pack.md) | pending | D1-7 | 1d |
| 9 | [add-plugin-install-and-grants](phase-09-add-plugin-install-and-grants.md) | pending | 3, 5, 7, 8 | 1d |
| 10 | [load-installed-plugins](phase-10-load-installed-plugins.md) | pending | 4, 7, 9, D1-8 | 1d |
| 11 | [require-process-origin](phase-11-require-process-origin.md) | pending | 10 | 4h |

Parallel waves (no shared files within a wave): {1, 5, 6, 8} → {2} → {3} → {4} → {7} → {9} → {10} → {11}. Phases 4 and 7 both edit `process/host.go`. Phases 1, 5, 6 and 8 can also run beside D1.

## Constraints
- `GOWORK=off`, `-mod=readonly`, `CGO_ENABLED=0`, Go 1.27.3; no new dependencies. Every public package added under `sdk/go` is permanent from the next tag.
- No shell: the host runs the installed `argv` with a clean environment, in the plugin's directory.

## Risks
- Untrusted code runs at install (registration snapshot) → it gets no grants, a clean environment, limits and file confinement (Phase 7).
- A plugin floods stderr or never answers → stderr is capped per plugin; each call has a deadline, and a hang kills the process and counts against the restart budget.

## References
- Design: `design/plugin-architecture.md` (Tiers, Enforcement 2–3 and 6, Developer tools) · `sdk/schema/v0.1/openrpc.json` · `../roadmap.md`, `../decisions.md`
