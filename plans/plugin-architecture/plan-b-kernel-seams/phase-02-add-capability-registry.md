---
phase: 2
title: "add-capability-registry"
status: completed
priority: P1
effort: "4h"
depends_on: [1]
---

# Phase 2: Add the capability registry

## Overview
Replace the image capability checks in ingress with a registry mapping a capability to its executor, so `images` can register itself in Plan C. An empty capability means text, as today.

## Tests
- [ ] Registering the same capability twice returns an error.
- [ ] A local tier decision with `Capability ""` still reaches text execution on both the native and the gateway path.
- [ ] Existing `internal/media/native_submission_test.go` and `internal/ingress/native_test.go` pass unchanged; the gateway still answers a local image decision with HTTP 409.
- [ ] A non-empty, unregistered capability blocks the native turn with a new message, "No executor for capability <name>" (deliberate addition).
- [ ] A `Server` built as a literal without `New` (as in `receipts_test.go`) falls back to text, never panics.

## Files
- **Create:** `internal/kernel/capability/registry.go`, `internal/kernel/capability/registry_test.go`
- **Modify:** `internal/ingress/native.go` (dispatch on the registry)
- **Modify:** `internal/ingress/server.go` (`New` registers `config.TextGeneration` and `config.ImageGeneration`; `execute` asks the registry)

## Steps
1. Write the failing tests above.
2. Add `Registry` with `Register` and `Lookup`; `Lookup("")` returns the text executor; a nil registry returns text.
3. Move the text path and `queueImage` behind executors registered in `ingress.New`, using the `config` constants.
4. Keep `config.RegisterImageWorker`: it lists image *workers*; the new registry maps *capabilities* to executors. Plan C moves workers to `images.worker`.

## Success Criteria
- [ ] No `d.Capability ==` comparisons remain in `internal/ingress`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/kernel/capability ./internal/ingress ./internal/media && make test`

## Risks
- Timing change for images → executors are plain function calls; no goroutines added.
