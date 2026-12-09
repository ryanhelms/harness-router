---
title: "Ship the SDK and the first private plugin"
status: pending
goal: "Built-ins fill kernel slots, sdk/go is a schema-first module with testkit and conformance, and images runs as a private plugin that can be disabled without breaking provider-first routing."
created: 2026-12-08
mode: default
tdd: true
---

# Ship the SDK and the first private plugin

## Goal
Built-ins fill kernel slots, `sdk/go` is a schema-first module with `testkit` and conformance, and `images` runs as a private plugin that can be disabled without breaking provider-first routing.

## Approach
Entry: Plan B Phases 4–6 merged to `develop` (they are not yet; Phase 3 and everything after it waits). Three tracks, joined at the end: **kernel** (broker hardening, `plugins:` setting, loader, and `kernel.generate`, `kernel.config.backend`, `kernel.operation`, `kernel.ui.panel` through slots); **SDK** (JSON Schema and OpenRPC, stdlib-only codegen with `Validate()`, `sdk/go` runtime, `testkit`, one example); **images** (pin behaviour, keep models whose owner is off, image fields into `Extensions`, move `internal/media` under `internal/plugins/private/images`, then eligibility, execution, `jobs` and the panel behind slots). Design: `design/plugin-architecture.md` phases 3–5.

## Success Criteria
- [ ] All existing race and acceptance tests pass unchanged, except where a phase names a compatibility alias.
- [ ] With `plugins.disabled: [images]`, or built with `-tags no_images`, a config that holds `mlx/ming` and an `image-generation` work type loads and provider-first routing works.
- [ ] No kernel package imports `internal/plugins/...`; private plugin code imports only stdlib, `sdk/go`, its own tree and an allowlist.
- [ ] `testkit` runs the conformance vectors against `sdk/examples/go/solid-color-worker`.
- [ ] `sdk/go` builds and tests as its own module with `GOWORK=off`; the generated code has no drift.

## Definition of Done
- test_suite_passes: make -C ~/GitHub/ryanhelms/harness-router test
- cmd_exits_zero: cd ~/GitHub/ryanhelms/harness-router/sdk/go && GOWORK=off go test -mod=readonly -race ./...
- cmd_exits_zero: cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go run -mod=readonly ./sdk/tools/codegen -check
- cmd_exits_zero: cd ~/GitHub/ryanhelms/harness-router && GOWORK=off CGO_ENABLED=0 go build -mod=readonly -tags no_images -o /dev/null ./cmd/harness-router
- cmd_exits_zero: cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -count=1 -run 'TestImagesDisabled' ./cmd/harness-router ./internal/ingress
- cmd_exits_zero: cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -count=1 -run TestImportBoundary ./packaging
- cmd_exits_zero: cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -count=1 -run Conformance ./sdk/examples/...
- shell: cd ~/GitHub/ryanhelms/harness-router && test ! -d internal/media && test -z "$(GOWORK=off go list -mod=readonly -deps ./internal/config ./internal/router ./internal/ingress ./internal/ui ./internal/egress | grep internal/plugins)"

Tagging `sdk/go/v0.1.0` (Phase 23) is outside the DoD: it needs approval first.

## Test Seams
Every command runs in `~/GitHub/ryanhelms/harness-router`. The repository has a non-module `vendor/` directory, so every Go command passes `-mod=readonly`. Every phase's Verify ends with `make test`; from Phase 11 on, `make test` also tests `sdk/go`.
- `go test ./cmd/harness-router -run Characterization` - Phase 1 guards Phases 8–21 - temp `HARNESS_ROUTER_HOME`
- `go test ./internal/kernel/...` - fails to compile until Phases 5, 10, 16 - none
- `go test ./packaging` - schema checks from Phase 4; boundary test from Phase 22 - none
- `cd sdk/go && go test ./...` - from Phase 11 - none

## Out of Scope
- Plan D: process host, `serve.Run`, `plugin conformance -- <cmd>`, sandbox-verified locality, broker size limits (in-process calls pass Go values), TypeScript and Python SDKs.
- Plan D/E: routing `kernel.privacy`, `.decision.voter`, `.adapter`, `.intent`, `.rules.matcher`, `.observe` through slots (Phase 10 only declares them); `Event.Native` into `Extensions` (sealed native-turn); policy-then-receipt setup order.
- Go vendoring of a tagged `sdk/go` (`vendor/` holds wrapper pins); enabling a plugin without a restart. See `decisions.md`.

## Phases

| # | Phase | Status | Depends on | Effort |
|---|---|---|---|---|
| 1 | [pin-image-behaviour](phase-01-pin-image-behaviour.md) | pending | - | 4h |
| 2 | [harden-broker](phase-02-harden-broker.md) | pending | - | 4h |
| 3 | [add-plugin-settings](phase-03-add-plugin-settings.md) | pending | Plan B 4–6 (entry) | 4h |
| 4 | [create-sdk-schema](phase-04-create-sdk-schema.md) | pending | - | 1d |
| 5 | [add-plugin-loader](phase-05-add-plugin-loader.md) | pending | 2, 3 | 1d |
| 6 | [add-contract-schemas](phase-06-add-contract-schemas.md) | pending | 4 | 1d |
| 7 | [add-codegen](phase-07-add-codegen.md) | pending | 4 | 1d |
| 8 | [keep-disabled-plugin-models](phase-08-keep-disabled-plugin-models.md) | pending | 1, 3 | 1d |
| 9 | [move-decision-image-fields](phase-09-move-decision-image-fields.md) | pending | 1 | 4h |
| 10 | [register-builtin-slots](phase-10-register-builtin-slots.md) | pending | 5 | 1d |
| 11 | [create-sdk-go-module](phase-11-create-sdk-go-module.md) | pending | 6, 7 | 4h |
| 12 | [move-job-id-to-extensions](phase-12-move-job-id-to-extensions.md) | pending | 9, 10 | 4h |
| 13 | [add-sdk-go-runtime](phase-13-add-sdk-go-runtime.md) | pending | 11 | 1d |
| 14 | [move-media-under-images](phase-14-move-media-under-images.md) | pending | 8, 12 | 1d |
| 15 | [add-testkit-and-example](phase-15-add-testkit-and-example.md) | pending | 13 | 1d |
| 16 | [add-kernel-host](phase-16-add-kernel-host.md) | pending | 5, 13 | 1d |
| 17 | [add-generate-admission](phase-17-add-generate-admission.md) | pending | 14 | 1d |
| 18 | [register-images-plugin](phase-18-register-images-plugin.md) | pending | 10, 16, 17 | 1d |
| 19 | [add-plugin-panel-host](phase-19-add-plugin-panel-host.md) | pending | 16 | 1d |
| 20 | [move-jobs-operation](phase-20-move-jobs-operation.md) | pending | 18 | 4h |
| 21 | [move-jobs-panel](phase-21-move-jobs-panel.md) | pending | 18, 19, 20 | 1d |
| 22 | [prove-images-optional](phase-22-prove-images-optional.md) | pending | 15, 20, 21 | 4h |
| 23 | [tag-sdk-go](phase-23-tag-sdk-go.md) | pending | 22 | 1h |

23 phases: the five-files-per-phase rule and three tracks force the count. Parallel waves (no shared files within a wave): {1, 2, 3, 4} → {5, 6, 7, 8, 9} → {10, 11} → {12, 13} → {14, 15, 16} → {17, 19} → {18} → 20 → 21 → 22 → 23. Phases 14, 18 and 21 exceed five files; each says why.

## Constraints
- No routing behaviour change; Phase 1 and the existing tests define unchanged. Wire formats stay: `NativeResult.JobID`/`JobURL`, `/api/jobs`, `job.html#job=…&receipt=…`, the `jobs` CLI and MCP tools, `worker_readiness` in `rules_config` output, top-level `job_id` in old telemetry rows.
- `GOWORK=off`, `-mod=readonly`, `CGO_ENABLED=0`; no new Go dependencies (ask first). Codegen and validators are stdlib-only.
- Brokered slots use `slots.Declare[broker.Handler]`; only a slot's owner calls it; Replace-slot callers check `len(replies)` and `replies[0].Err`.

## Risks
- Disabled-owner configs lock routing → Phase 8 makes unknown protocols "unavailable", never invalid; Phase 22 tests both disable paths.
- `git mv internal/media` collides with parallel branches → no other phase in Phase 14's wave edits a file that imports `media`.
- The images receipt key moves to `Host.State()`, so job links minted before the upgrade stop working (they expire in 24 h anyway) → release note.

## Plan B handoff notes
All ten are covered: Phase 2 (panics, pre-emptive deadline, non-blocking spans, `workspace.read`), 5 (fixed-identity client, internal grants, configured order), 10 (Replace-slot reply checks), 12 (extensions cap), 13 and 16 (typed adapters over `broker.Handler`, registrar without order), 18 (only the owner calls `images.worker`). Size limits go to Plan D; policy-then-receipt to Plan E.

## References
- Design: `design/plugin-architecture.md` · Roadmap and decisions: `../roadmap.md`, `../decisions.md` · Plan B: `../plan-b-kernel-seams/plan.md`
