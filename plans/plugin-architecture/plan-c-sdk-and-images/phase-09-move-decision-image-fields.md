---
phase: 9
title: "move-decision-image-fields"
status: pending
priority: P1
effort: "4h"
depends_on: [1]
---

# Phase 9: Move `ImageSize` and `WorkerReadiness` into `Decision.Extensions`

## Overview
Remove the image-specific fields from `router.Decision`. They move to `Extensions["images"]` as `{"size": n, "worker_readiness": "unknown"}`. Outputs keep their keys.

## Tests (write first)
- [ ] A routed image decision carries `Extensions["images"].size`; queueing uses it.
- [ ] Preview: `rules_config` output still has `decision.worker_readiness: "unknown"`, read from the extension.
- [ ] A text decision has no `images` extension.
- [ ] Phase 1 tests pass unchanged.

## Files
- **Modify:** `internal/router/router.go` (drop `ImageSize`, `WorkerReadiness`; add `ImagesExtension` helpers, temporary until Phase 17)
- **Modify:** `internal/router/worktype.go` (write the extension)
- **Modify:** `internal/ingress/native.go` (`queueImage` reads the size from the extension)
- **Modify:** `cmd/harness-router/rules_config.go` (`worker_readiness` from the extension)
- **Modify:** `internal/router/worktype_test.go`

## Steps
1. Write the failing tests.
2. Add a typed get and set pair for the `images` namespace. Phase 17 moves it into the images package.
3. Replace each field use; the compiler finds them all.

## Success Criteria
- [ ] Router, ingress and CLI tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/router ./internal/ingress ./cmd/harness-router && make test`

## Risks
- `Decision.Extensions` is sanitized only at record time, not when the decision is made → the helper writes valid JSON; a test checks that the recorded event keeps it.
