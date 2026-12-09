---
phase: 10
title: "add-testkit-and-example"
status: completed
priority: P1
effort: "1d"
depends_on: [9]
---

# Phase 10: Add `testkit` and one example plugin

## Overview
`testkit` gives plugin authors a fake host and broker and runs the shared conformance vectors in process. The example plugin contributes to `images.worker` and renders a solid-colour PNG with `image/png`. It is the exit criterion's "one example plugin". The process runner (`plugin conformance -- <cmd>`) is Plan D.

## Tests (write first)
- [ ] `TestFakeHost`: `testkit.NewHost(t, testkit.Grants(...))` records `Register` calls and returns a fake broker that enforces labels with the same table as the kernel.
- [ ] `TestConformance` (example, `plugin_test.go`): `testkit.RunConformance(t, plugin, "imageworker.v1")` runs every vector. Valid requests get a reply that passes `Validate()`; invalid requests are refused before the implementation runs.
- [ ] `TestConformanceCatchesBrokenPlugin`: a deliberately broken copy in `testdata` fails `RunConformance`, and the failure names the vector.
- [ ] The example's `render` rejects a size outside `describe().square_sizes` with `invalid`.

## Files
- **Create:** `sdk/go/testkit/host.go` (fake `Host`, `Broker`, in-memory `State`)
- **Create:** `sdk/go/testkit/conformance.go`
- **Create:** `sdk/go/testkit/testkit_test.go`
- **Create:** `sdk/examples/go/solid-color-worker/plugin.go`
- **Create:** `sdk/examples/go/solid-color-worker/plugin_test.go`

## Steps
1. Write the failing tests.
2. Put the example in the root module, so root `make test` runs it against `sdk/go` through the `replace`, as a third party would consume the module.
3. `testkit` imports only `sdk/go` and stdlib.

## Success Criteria
- [ ] Both modules test green.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./sdk/examples/...) && grep -q -- '--- PASS: TestConformance' <<<"$out" && out2=$(cd sdk/go && GOWORK=off go test -mod=readonly -count=1 -v ./testkit) && grep -q -- '--- PASS: TestConformanceCatchesBrokenPlugin' <<<"$out2" && make test`

## Risks
- The fake broker drifts from the kernel's label rules → Phase 11 runs one label-table test against both.
