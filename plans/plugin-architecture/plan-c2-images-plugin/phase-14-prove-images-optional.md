---
phase: 14
title: "prove-images-optional"
status: completed
priority: P1
effort: "4h"
depends_on: [11, 13]  # also C1 Phase 10
---

# Phase 14: Prove images is optional and finish the import boundary

## Overview
Show the exit criterion two ways: disabled in config, and not built. Complete the import-boundary test with its kernel half: kernel packages, and their tests, may not import `internal/plugins`; `sdk/go` imports only stdlib and itself. `doctor` lists plugins that are off and the contributions they took with them.

## Tests (write first)
- [ ] `TestImagesDisabledKeepsProviderFirst` (cmd): a home with `mlx/ming`, an enabled `image-generation` work type, `routing_mode: provider_first` and `plugins.disabled: [images]`. The daemon starts. An image prompt routes exactly as with no image work type. Text routing is unchanged. `doctor` reports images disabled. It runs both with and without `-tags no_images`.
- [ ] `TestImagesDisabledIngress` (ingress): a server with no images contribution. `jobs` returns 503, `/api/jobs` returns 404, and `/v1/models` is unchanged.
- [ ] `TestImportBoundary` (packaging): the kernel half fails on `testdata` fixtures (a kernel test importing a plugin; `sdk/go` importing the router) and passes on the tree. The plugin half from Phase 8 has no exceptions left except the root `bundle` package.

## Files
- **Create:** `cmd/harness-router/images_disabled_test.go`
- **Create:** `internal/ingress/images_disabled_test.go`
- **Modify:** `packaging/import_boundary_test.go` (kernel and `sdk/go` halves)
- **Modify:** `Makefile` (`test` also runs `$(GO) vet -mod=readonly -tags no_images ./...` and `$(GO) test -mod=readonly -race -tags no_images ./cmd/harness-router`; only `cmd` files carry the tag)
- **Modify:** `cmd/harness-router/main.go` (`doctor` prints the loader's disabled report)

## Steps
1. Write the tests; the fixtures prove the boundary test can fail.
2. Fix any import the test finds; do not widen the allowlist without recording why.

## Success Criteria
- [ ] Every DoD line in `plan.md` passes.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^(TestImagesDisabled|TestImportBoundary)' ./cmd/harness-router ./internal/ingress ./packaging) && grep -q -- '--- PASS: TestImagesDisabledKeepsProviderFirst' <<<"$out" && grep -q -- '--- PASS: TestImagesDisabledIngress' <<<"$out" && grep -q -- '--- PASS: TestImportBoundary' <<<"$out" && make test`

## Risks
- `make test` gets slower with the `no_images` pass → it covers `cmd/harness-router` only.
