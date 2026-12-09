---
title: "Plan D2: the process host, install and revocation"
status: pending
goal: "A third-party voter installs from a pinned archive, runs as a separate, confined process over JSON-RPC on stdio with limits and a restart budget, and loads in shadow mode with only the grants the user gave; revoked pins never load, and an upgraded pin returns to shadow."
created: 2026-12-08
mode: default
tdd: true
---

# Plan D2: the process host, install and revocation

## Goal
A third-party voter installs from a pinned archive, runs as a separate, confined process over JSON-RPC 2.0 on stdio with limits and a restart budget, and loads in shadow mode with only the grants the user gave. Revoked pins never load. An upgraded pin runs in shadow until it is verified again.

## Approach
Entry: D1 Phases 1–3 (private gate, `voter.v1`, host adapter). Design phase 7, host half. One JSON-RPC codec in `sdk/go/rpc` serves both sides: the kernel's process host and the plugin's `serve.Run`. Every process plugin loads at the third-party tier: until a release key exists, private sidecars are pinned like third-party plugins (no `plugin sign`). In D a process plugin may contribute only `voter.v1` and declares no slots. Install snapshots the registration, so `Register` starts nothing and the process starts on its first call.

Confinement lives in Plan D3 Phases 1–4: every third-party process starts through a router shim that applies a deny-by-default sandbox, so it cannot read the user's home, rewrite its trust records or read the router token. D2 Phases 1–5 need no sandbox; Phases 7–8 wait for D3 Phase 4, so no unconfined third-party process ever runs outside a test. The plugin identity is ID, version and pin. Trust records live under `<home>/plugins/`: `installed.json` (CLI-written), `quarantine.json` (daemon-written), `rollout.json` and `receipts/`. Plans: D1 `../plan-d1-shadow-mode/plan.md`, D3 `../plan-d3-sandbox-locality/plan.md`, D4 `../plan-d4-language-sdks/plan.md`.

## Success Criteria
- [ ] All existing race and acceptance tests pass unchanged.
- [ ] A call that carries a label the plugin lacks never writes a byte to its stdin; frames over the size limit are refused both ways.
- [ ] A pin mismatch, a revoked pin, a reserved ID or a changed package tree stops the plugin from installing or loading.
- [ ] An upgraded plugin runs in shadow in a promoted workspace until `plugin verify` passes for the new pin.
- [ ] A slow live voter is not quarantined by one hang; a crashing one is, after 3 incarnations.
- [ ] A third-party entry that the process host did not build is refused by the loader.

## Definition of Done
- test_suite_passes: make -C ~/GitHub/ryanhelms/harness-router test
- cmd_exits_zero: cd ~/GitHub/ryanhelms/harness-router/sdk/go && GOWORK=off go test -mod=readonly -race ./rpc/... ./serve/...
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestProcess' ./internal/kernel/process) && grep -q -- '--- PASS: TestProcessLabelDeniedWritesNothing' <<<"$out" && grep -q -- '--- PASS: TestProcessFrameLimit' <<<"$out"
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^(TestInstalled|TestUpgradeReturnsToShadow)' ./cmd/harness-router) && grep -q -- '--- PASS: TestInstalledVoterLoadsInShadow' <<<"$out" && grep -q -- '--- PASS: TestUpgradeReturnsToShadow' <<<"$out" && grep -q -- '--- PASS: TestInstalledRevokedPinRefused' <<<"$out"

## Test Seams
Every `go` command, in CI and in each `TestMain` build, runs with `GOWORK=off` and `-mod=readonly` (`CGO_ENABLED=0` for builds); `vendor/` has no `modules.txt`. Every Verify greps for named passing tests and ends with `make test`, run from the repository root.
- `internal/kernel/process/processtest` - runs a Go plugin through `serve` over in-memory pipes: the real protocol without `exec` - none
- `go test ./internal/kernel/process` - `TestMain` builds `sdk/examples/go/keyword-voter` into a temp directory - Go toolchain only
- `go test ./cmd/harness-router -run Installed` - temp `HARNESS_ROUTER_HOME`; launches from a router binary copied to `<home>/bin/<target>/<sha>/` - Linux or macOS
- `revocation.SetForTest` - replaces the embedded list; refused outside `go test` - none

## Out of Scope
- The sandbox, confinement and verified locality (D3). TypeScript, Python and `plugin conformance -- <cmd>` (D4).
- `plugin sign`, release-key verification, SBOM and provenance in `pack`: they need the release key and new tooling. `plugin new` and `plugin dev`: Plan E.
- `host.workspace` and `slot.call` over the protocol: `voter.v1` carries no path and process plugins own no slots in D. Process `ui.panel`, `operation` or `generate` contributions: Plan E.

## Dependencies needing approval
None. The standard library, plus `golang.org/x/sys/unix` (already a direct requirement at v0.31.0) for `flock`. Do not bump it.

## Phases

| # | Phase | Status | Depends on | Effort |
|---|---|---|---|---|
| 1 | [add-rpc-codec](phase-01-add-rpc-codec.md) | pending | - | 1d |
| 2 | [add-go-serve-runtime](phase-02-add-go-serve-runtime.md) | pending | 1, D1-2 | 1d |
| 3 | [add-process-host](phase-03-add-process-host.md) | pending | 2, D1-3 | 2d |
| 4 | [add-restart-budget](phase-04-add-restart-budget.md) | pending | 3 | 1d |
| 5 | [add-revocation-list](phase-05-add-revocation-list.md) | pending | - | 4h |
| 6 | [add-plugin-validate-and-pack](phase-06-add-plugin-validate-and-pack.md) | pending | 2 | 1d |
| 7 | [add-plugin-install-and-grants](phase-07-add-plugin-install-and-grants.md) | pending | 3, 5, 6, D1-10, D3-4 | 1d |
| 8 | [load-installed-plugins](phase-08-load-installed-plugins.md) | pending | 4, 7, D1-11, D3-4 | 1d |
| 9 | [add-process-origin](phase-09-add-process-origin.md) | pending | 3 | 4h |
| 10 | [require-process-origin](phase-10-require-process-origin.md) | pending | 9, D1-10 | 4h |

Waves (no shared files within a wave): {1, 5} → {2} → {3} → {4, 6} → {7, 9} → {8, 10}. Phases 4 and 9 both edit `process/host.go`; D3 Phases 1–4 run between {3} and {7}.

## Constraints
- `GOWORK=off`, `-mod=readonly`, `CGO_ENABLED=0`, Go 1.27.3; no new dependencies. Every public package added under `sdk/go` is permanent from the next tag.
- No shell: the host runs the installed `argv` with a clean environment, in the plugin's directory. Trust records are written by temp file and rename under an exclusive `flock`.

## Risks
- Untrusted code runs at install (registration snapshot) → it runs confined (D3 Phase 4), with no grants and a clean environment.
- A plugin floods stderr or never answers → stderr is capped per plugin; a deadline abandons the call, and a kill follows only after a grace period.

## References
- Design: `design/plugin-architecture.md` (Tiers, Enforcement 2–3 and 6, Developer tools) · `sdk/schema/v0.1/openrpc.json` · `../roadmap.md`, `../decisions.md`
