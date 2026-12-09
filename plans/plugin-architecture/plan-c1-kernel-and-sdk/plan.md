---
title: "Plan C1: register built-ins as slots and ship the Go SDK"
status: pending
goal: "Built-ins fill kernel slots through a loader with per-plugin clients, and sdk/go is a schema-first module with a runtime, testkit, a kernel host and one example plugin that passes conformance."
created: 2026-12-09
mode: default
tdd: true
---

# Plan C1: register built-ins as slots and ship the Go SDK

## Goal
Built-ins fill kernel slots through a loader with per-plugin clients, and `sdk/go` is a schema-first module with a runtime, `testkit`, a kernel host and one example plugin that passes conformance.

## Approach
Entry: Plan B shipped. Phases 4 and 5 are on `develop`; Phase 7 also needs Plan B Phase 6 (reload and watch through the backend). Two tracks. **Kernel:** harden the broker and add delivery to one named contributor; add the `plugins:` setting and a loader; route `kernel.generate` (one selected generator per call) and `kernel.config.backend` through the registry. **SDK:** JSON Schema 2020-12 and OpenRPC, stdlib-only codegen with `Validate()`, the `sdk/go` module, a hand-written runtime, `testkit` with one example, and the kernel host that adapts SDK plugins. Plan C2 (`../plan-c2-images-plugin/plan.md`) extracts images on top of it. Design: `design/plugin-architecture.md` phases 3–4.

## Success Criteria
- [ ] All existing race and acceptance tests pass unchanged.
- [ ] A generator call reaches only the selected contributor, with `prompt` always and `private` on private turns.
- [ ] `testkit` runs the conformance vectors against `sdk/examples/go/solid-color-worker`.
- [ ] `sdk/go` builds and tests as its own module with `GOWORK=off`; the generated code has no drift.

## Definition of Done
- test_suite_passes: make -C ~/GitHub/ryanhelms/harness-router test
- cmd_exits_zero: cd ~/GitHub/ryanhelms/harness-router/sdk/go && GOWORK=off go test -mod=readonly -race ./...
- cmd_exits_zero: cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go run -mod=readonly ./sdk/tools/codegen -check
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestConformance$' ./sdk/examples/go/solid-color-worker) && grep -q -- '--- PASS: TestConformance' <<<"$out"
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestGenerateDeliversOnlyToSelected$' ./internal/ingress) && grep -q -- '--- PASS: TestGenerateDeliversOnlyToSelected' <<<"$out"

## Test Seams
Every command runs in `~/GitHub/ryanhelms/harness-router`. The non-module `vendor/` directory means every root Go command passes `-mod=readonly`. Every Verify names its new tests and greps for `--- PASS`, because `go test -run X` exits 0 when X does not exist. Every Verify ends with `make test`; from Phase 8, `make test` also tests `sdk/go`.
- `go test ./internal/kernel/...` - new packages fail to compile until Phases 4, 11 - none
- `go test ./packaging -run TestSDKSchema` - from Phase 3 - none
- `cd sdk/go && go test ./...` - from Phase 8 - none

## Out of Scope
- Images extraction, the panel host, the import-boundary test, the `sdk/go` tag - Plan C2.
- Plan D: process host, `serve.Run`, `plugin conformance -- <cmd>`, sandbox-verified locality, broker size limits (in-process calls pass Go values), TypeScript and Python SDKs.
- Plan D/E: routing `kernel.privacy`, `.decision.voter`, `.adapter`, `.intent`, `.rules.matcher`, `.observe` through slots (Phase 7 declares them only); policy-then-receipt setup order. See `../decisions.md`.

## Phases

| # | Phase | Status | Depends on | Effort |
|---|---|---|---|---|
| 1 | [harden-broker](phase-01-harden-broker.md) | pending | - | 1d |
| 2 | [add-plugin-settings](phase-02-add-plugin-settings.md) | pending | - | 4h |
| 3 | [create-sdk-schema](phase-03-create-sdk-schema.md) | pending | - | 1d |
| 4 | [add-plugin-loader](phase-04-add-plugin-loader.md) | pending | 1, 2 | 1d |
| 5 | [add-contract-schemas](phase-05-add-contract-schemas.md) | pending | 3 | 1d |
| 6 | [add-codegen](phase-06-add-codegen.md) | pending | 3 | 3d |
| 7 | [register-builtin-slots](phase-07-register-builtin-slots.md) | pending | 4, Plan B 6 | 1d |
| 8 | [create-sdk-go-module](phase-08-create-sdk-go-module.md) | pending | 5, 6 | 4h |
| 9 | [add-sdk-go-runtime](phase-09-add-sdk-go-runtime.md) | pending | 8 | 1d |
| 10 | [add-testkit-and-example](phase-10-add-testkit-and-example.md) | pending | 9 | 1d |
| 11 | [add-kernel-host](phase-11-add-kernel-host.md) | pending | 4, 9 | 1d |

Parallel waves (no shared files within a wave): {1, 2, 3} → {4, 5, 6} → {7, 8} → {9} → {10, 11}. Plan C2's Phase 3 edits `ingress/native.go` and must wait for Phase 7.

## Constraints
- No routing behaviour change. `GOWORK=off`, `-mod=readonly`, `CGO_ENABLED=0`; no new Go dependencies (ask first).
- Brokered slots use `slots.Declare[broker.Handler]`; only a slot's owner calls it.

## Risks
- Codegen grows past its subset → golden tests and `-check` gate every change; estimated at 3 days.
- Startup order changes (backend, then `plugins:`, then resolve, then decode) → Phase 7 tests a fresh home and an existing home.

## Plan B handoff notes
Phase 1: panic recovery, pre-emptive deadline, non-blocking spans, `workspace.read`. Phase 4: fixed-identity client, internal grants, configured order. Phases 9 and 11: typed adapters over `broker.Handler`, registrar without order. Phase 7: no brokered Replace slot exists, so the reply-count rule becomes "no provider, or `Begin` fails, fails closed". Extensions cap and owner-only `images.worker` calls: C2. Size limits: Plan D. Policy-then-receipt: Plan E.

## Audit
- `reports/audit-261209-plan-c.md` (revise-before-cook; dispositions recorded 2026-12-09; covers C1 and C2)

## References
- Design: `design/plugin-architecture.md` · Roadmap and decisions: `../roadmap.md`, `../decisions.md` · Plan C2: `../plan-c2-images-plugin/plan.md`
