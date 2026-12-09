---
phase: 15
title: "add-testkit-and-example"
status: pending
priority: P1
effort: "1d"
depends_on: [13]
---

# Phase 15: Add `testkit` and one example plugin

## Overview
`testkit` gives plugin authors a fake host and broker and runs the shared conformance vectors in process. The example plugin contributes to `images.worker` and renders a solid-colour PNG with `image/png`. It is the exit criterion's "one example plugin". The process runner (`plugin conformance -- <cmd>`) is Plan D.

## Tests (write first)
- [ ] `testkit.NewHost(t, testkit.Grants(...))` records `Register` calls and returns a fake broker that enforces labels the same way as the kernel table.
- [ ] `testkit.RunConformance(t, plugin, "imageworker.v1")` runs every vector: valid requests get a reply that passes `Validate()`; invalid requests are refused before the implementation runs.
- [ ] The example passes `RunConformance`; a deliberately broken copy in `testdata` fails it with the vector name.
- [ ] The example's `render` rejects a size outside `describe().square_sizes` with `invalid`.

## Files
- **Create:** `sdk/go/testkit/host.go` (fake `Host`, `Broker`, `State` in memory)
- **Create:** `sdk/go/testkit/conformance.go`
- **Create:** `sdk/go/testkit/testkit_test.go`
- **Create:** `sdk/examples/go/solid-color-worker/plugin.go`
- **Create:** `sdk/examples/go/solid-color-worker/plugin_test.go`

## Steps
1. Write the failing tests.
2. Put the example in the root module, so root `make test` runs it against `sdk/go` through the `replace`. That matches how a third party consumes the module.
3. `testkit` imports only `sdk/go` and stdlib (`testing`).

## Success Criteria
- [ ] Both modules test green.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./sdk/examples/... && make test`

## Risks
- The fake broker drifts from the kernel's label rules → Phase 16 runs the same label table test against both.
