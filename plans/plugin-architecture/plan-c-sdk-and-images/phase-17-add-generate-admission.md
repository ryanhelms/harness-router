---
phase: 17
title: "add-generate-admission"
status: pending
priority: P1
effort: "1d"
depends_on: [14]
---

# Phase 17: Move image eligibility behind a generator admission hook

## Overview
Remove the image-specific branches from the router and the voter prompt. The router gets one hook per non-text capability: `Admit(prompt facts, work type, candidates) → kept candidates, readiness, extension`, plus a voter hint `{yes, no}`. The image code moves verbatim into the images package: `imageMeta`, `asksImage`, `imageRequestSize`, size support and the 1024 default. This phase wires the hook directly from `cmd`; Phase 18 puts it behind `kernel.generate`.

## Tests (write first)
- [ ] Router tests with a fake admitter: a non-text work type with no admitter is ineligible, which is the disabled case.
- [ ] Phase 1 size, preview and voter-gating tests pass unchanged with the images admitter.
- [ ] The voter prompt for an image work type is byte-identical to today (`egress/worktype.go`).
- [ ] `router`, `egress` and `config` no longer reference `ImageGeneration` except as the capability name, nor `ImageWorker`, `SupportsSize` or `SquareSizes`.

## Files
- **Modify:** `internal/router/worktype.go` (call `Engine.Admitters[capability]`; drop image branches)
- **Modify:** `internal/router/router.go` (`Admitter` interface, `Engine.Admitters`; drop the Phase 9 helpers)
- **Modify:** `internal/egress/worktype.go` (voter hint from the admitter)
- **Create:** `internal/plugins/private/images/admit.go` (moved logic and the `images` extension helpers)
- **Create:** `internal/plugins/private/images/admit_test.go`

## Steps
1. Write the failing tests.
2. Move the code; change only names.
3. Remove the `config.ImageWorker` shim and its sizes (Phase 8, step 2).
4. `cmd/harness-router/plugins.go` sets `engine.Admitters` and the egress hint for now (one-line change, not counted).

## Success Criteria
- [ ] Router, egress, images and Phase 1 tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/router ./internal/egress ./internal/plugins/... ./internal/ingress ./cmd/harness-router && make test`

## Risks
- `Engine.Available` already stands in for worker readiness → fold it into `Admit` here, so readiness has one path.
