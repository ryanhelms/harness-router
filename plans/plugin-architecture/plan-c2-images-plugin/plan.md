---
title: "Plan C2: extract images as the first private plugin"
status: pending
goal: "images runs as a private plugin with the nested slot images.worker and its own dashboard panel; disabling it or building without it leaves provider-first routing working; sdk/go is tagged v0.1.0."
created: 2026-12-09
mode: default
tdd: true
---

# Plan C2: extract images as the first private plugin

## Goal
`images` runs as a private plugin with the nested slot `images.worker` and its own dashboard panel. (`Host.State()` ships and is tested in C1 Phase 11; once receipts became a kernel service, images had no use for it.) Disabling it, or building without it, leaves provider-first routing working. `sdk/go` is tagged `v0.1.0`.

## Approach
Entry: Plan C1 Phases 7 and 11 for the phases that list them; Phases 1, 2 and 5 can start earlier. Pin today's behaviour behind an editable fixture. Reserve the first-party image model IDs so an off or unbuilt images plugin leaves its models valid but ineligible, while unknown protocols stay fatal. Move image fields into `Extensions` under a private-turn allowlist. Move `internal/media` under `internal/plugins/private/images`. Then put eligibility, execution, `jobs` and the panel behind slots. Plugin code uses only SDK types; `cmd` and `internal/kernel/host` adapt. Design: `design/plugin-architecture.md` phase 5.

## Success Criteria
- [ ] All existing race and acceptance tests pass unchanged, or through the compatibility helpers a phase names.
- [ ] With `plugins.disabled: [images]`, or built with `-tags no_images`, a config that holds `mlx/ming` and an `image-generation` work type loads, and provider-first routing works. An unknown protocol still fails to load.
- [ ] No kernel package or kernel test imports `internal/plugins/...`; plugin code imports only stdlib, `sdk/go`, its own tree, `go.mod` modules and one allowlisted package.
- [ ] `sdk/go/v0.1.0` resolves from an empty module outside the repository (after approval).

## Definition of Done
- test_suite_passes: make -C ~/GitHub/ryanhelms/harness-router test
- cmd_exits_zero: cd ~/GitHub/ryanhelms/harness-router && GOWORK=off CGO_ENABLED=0 go build -mod=readonly -tags no_images -o /dev/null ./cmd/harness-router
- shell: cd ~/GitHub/ryanhelms/harness-router && deps=$(GOWORK=off go list -mod=readonly -tags no_images -deps ./cmd/harness-router) && ! grep -q internal/plugins <<<"$deps"
- shell: cd ~/GitHub/ryanhelms/harness-router && test ! -d internal/media && deps=$(GOWORK=off go list -mod=readonly -deps ./internal/config ./internal/router ./internal/ingress ./internal/ui ./internal/egress ./internal/kernel/...) && ! grep -q internal/plugins <<<"$deps"
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestImagesDisabled' ./cmd/harness-router ./internal/ingress) && grep -q -- '--- PASS: TestImagesDisabledKeepsProviderFirst' <<<"$out" && grep -q -- '--- PASS: TestImagesDisabledIngress' <<<"$out"
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestImportBoundary' ./packaging) && grep -q -- '--- PASS: TestImportBoundary' <<<"$out"

Tagging `sdk/go/v0.1.0` (Phase 15) is outside the DoD: it needs approval first.

## Test Seams
Every Verify names its new tests and greps for `--- PASS`, and ends with `make test`.
- `go test ./cmd/harness-router -run Characterization` - Phase 1 guards Phases 2–14; only `images_fixture_test.go` may change - temp `HARNESS_ROUTER_HOME`
- `go test ./packaging -run TestImportBoundary` - plugin half from Phase 8, kernel half from Phase 14 - none

## Out of Scope
- Plan D: process plugins, sandbox-verified locality, a remote panel asset fetch.
- `Event.Native` into `Extensions` (sealed native-turn; Plan E); enabling a plugin without a restart.

## Phases

| # | Phase | Status | Depends on | Effort |
|---|---|---|---|---|
| 1 | [pin-image-behaviour](phase-01-pin-image-behaviour.md) | pending | - | 1d |
| 2 | [reserve-image-models](phase-02-reserve-image-models.md) | pending | 1 | 1d |
| 3 | [move-decision-image-fields](phase-03-move-decision-image-fields.md) | pending | 1, C1-7 | 4h |
| 4 | [move-job-id-to-extensions](phase-04-move-job-id-to-extensions.md) | pending | 3 | 4h |
| 5 | [add-image-test-fixtures](phase-05-add-image-test-fixtures.md) | pending | 2 | 4h |
| 6 | [move-media-under-images](phase-06-move-media-under-images.md) | pending | 4, 5 | 1d |
| 7 | [move-image-eligibility](phase-07-move-image-eligibility.md) | pending | 6, C1-11 | 1d |
| 8 | [drop-image-worker-shim](phase-08-drop-image-worker-shim.md) | pending | 7 | 4h |
| 9 | [add-plugin-panel-host](phase-09-add-plugin-panel-host.md) | pending | 6, C1-11 | 1d |
| 10 | [register-images-plugin](phase-10-register-images-plugin.md) | pending | 8, C1-7, C1-11 | 1d |
| 11 | [wire-images-into-cli](phase-11-wire-images-into-cli.md) | pending | 10 | 4h |
| 12 | [move-jobs-operation](phase-12-move-jobs-operation.md) | pending | 10 | 4h |
| 13 | [move-jobs-panel](phase-13-move-jobs-panel.md) | pending | 9, 12 | 1d |
| 14 | [prove-images-optional](phase-14-prove-images-optional.md) | pending | 11, 13, C1-10 | 4h |
| 15 | [tag-sdk-go](phase-15-tag-sdk-go.md) | pending | 14 | 4h |

Parallel waves (no shared files within a wave): {1} → {2, 3*} → {4, 5} → {6} → {7, 9} → {8} → {10} → {11, 12} → {13} → {14} → {15}. *Phase 3 also waits for C1 Phase 7. Phases 6, 10 and 13 exceed five files; each says why.

## Constraints
- No routing behaviour change. Wire formats stay: `NativeResult.JobID`/`JobURL`, `/api/jobs`, `job.html#job=…&receipt=…` (including links minted before the upgrade), the `jobs` CLI and MCP tools, `image_size`/`worker_readiness` in decisions, top-level `job_id` in trace output, `image_worker` in work-type summaries, the gateway 409 for local image decisions.
- Unknown protocols stay fatal; only reserved first-party IDs may be unavailable. `GOWORK=off`, `-mod=readonly`; no new Go dependencies (ask first).

## Risks
- `git mv internal/media` collides with parallel branches → Phase 6 runs alone in its wave.
- Abandoned in-process handlers keep running → `run` checks `ctx` before `Submit` (Phase 10).

## Audit
- `../plan-c1-kernel-and-sdk/reports/audit-261209-plan-c.md` (covers C1 and C2)

## References
- Design: `design/plugin-architecture.md` · `../roadmap.md`, `../decisions.md` · Plan C1: `../plan-c1-kernel-and-sdk/plan.md`
