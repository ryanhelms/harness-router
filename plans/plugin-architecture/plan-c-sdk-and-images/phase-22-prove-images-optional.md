---
phase: 22
title: "prove-images-optional"
status: pending
priority: P1
effort: "4h"
depends_on: [15, 20, 21]
---

# Phase 22: Prove images is optional and enforce the import boundary

## Overview
Show the exit criterion two ways: disabled in config, and not built. Add the import-boundary test from the design, made stricter so it means something: private plugin code may import only stdlib, `sdk/go`, its own subtree, modules already in `go.mod`, and an explicit allowlist. Kernel packages may not import `internal/plugins`. `doctor` lists plugins that are off and the contributions they took with them.

## Tests (write first)
- [ ] `TestImagesDisabledKeepsProviderFirst` (cmd): home with `mlx/ming`, an enabled `image-generation` work type, `routing_mode: provider_first`, `plugins.disabled: [images]`. The daemon starts. An image prompt hands off to the provider or follows text rules exactly as with no image work type. Text routing is unchanged. `doctor` reports images disabled.
- [ ] `TestImagesDisabledIngress` (ingress): a server built with no images plugin registered. `jobs` returns 503, `/api/jobs` returns 404, `/v1/models` is unchanged. `TestImagesDisabledKeepsProviderFirst` also runs under `-tags no_images`.
- [ ] `TestImportBoundary` (packaging): fails on a fixture under `testdata/` that imports `internal/kernel/slots` and on one that imports `internal/config`. Passes on the tree. The allowlist holds only `github.com/ryanhelms/harness-router` (root `bundle`, for worker scripts) for `images/media`.
- [ ] `TestImportBoundary` also fails if `internal/{config,router,ingress,ui,egress,kernel}` imports `internal/plugins`, or if `sdk/go` imports anything outside stdlib and itself. It scans `_test.go` files too: kernel tests may not import plugins either.

## Files
- **Create:** `cmd/harness-router/images_disabled_test.go`
- **Create:** `internal/ingress/images_disabled_test.go`
- **Create:** `packaging/import_boundary_test.go` (uses `go/parser`; no `go list` subprocess)
- **Modify:** `Makefile` (`test` also runs `$(GO) vet -mod=readonly -tags no_images ./...` and `$(GO) test -mod=readonly -race -tags no_images ./cmd/harness-router`; only `cmd` files carry the tag)
- **Modify:** `cmd/harness-router/main.go` (`doctor` prints the loader's disabled report)

## Steps
1. Write the tests; the boundary fixtures prove the test can fail.
2. Fix any import the test finds; do not widen the allowlist without recording why.

## Success Criteria
- [ ] Every DoD line in `plan.md` passes.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -count=1 -run 'TestImagesDisabled|TestImportBoundary' ./cmd/harness-router ./internal/ingress ./packaging && make test`

## Risks
- `make test` gets slower with the `no_images` pass → it covers `cmd/harness-router` only.
