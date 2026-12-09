---
phase: 8
title: "drop-image-worker-shim"
status: completed
priority: P1
effort: "4h"
depends_on: [7]
---

# Phase 8: Drop the `config.ImageWorker` shim and start the boundary test

## Overview
Remove `config.ImageWorker`, `SupportsSize` and `SquareSizes` from `config`. Sizes become images data. `WorkModelSummary.image_worker` (with `square_sizes`) stays in `/api/work-types` and `config get`: it is filled from the generator's `describe` through a hook `cmd` sets. Add the plugin half of the import-boundary test now, so later phases cannot slip kernel imports into plugin code.

## Tests (write first)
- [ ] `TestWorkTypeSummaryKeepsImageWorker`: the summary still lists `image_worker.square_sizes` for ming and flux3.
- [ ] `config`, `router` and `egress` no longer reference `ImageWorker`, `SupportsSize` or `SquareSizes` (a grep test).
- [ ] `TestImportBoundaryPlugins` (packaging): `internal/plugins/private/**`, test files included, imports only stdlib, `sdk/go`, its own tree, `go.mod` modules, and the root `bundle` package (for `images/media`). It fails on a `testdata` fixture that imports `internal/config`. `media/native_submission_test.go` is allowlisted until Phase 10, with that phase named.

## Files
- **Modify:** `internal/config/worktype.go` (drop the shim)
- **Modify:** `internal/config/worktype_store.go` (`image_worker` from the hook)
- **Create:** `packaging/import_boundary_test.go` (plugin half; uses `go/parser`)
- **Create:** `packaging/testdata/boundary/` (failing fixtures)
- **Modify:** `cmd/harness-router/plugins.go` (set the summary hook)

## Steps
1. Write the failing tests.
2. Remove the shim; fix the callers the compiler finds.

## Success Criteria
- [ ] Config, packaging and Phase 1 tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/config ./packaging) && grep -q -- '--- PASS: TestWorkTypeSummaryKeepsImageWorker' <<<"$out" && grep -q -- '--- PASS: TestImportBoundaryPlugins' <<<"$out" && make test`

## Risks
- The allowlist grows quietly → every entry names the phase that removes it, or a decision.
