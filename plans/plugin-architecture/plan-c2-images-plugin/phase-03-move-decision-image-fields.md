---
phase: 3
title: "move-decision-image-fields"
status: completed
priority: P1
effort: "4h"
depends_on: [1]  # also C1 Phase 7 (both edit ingress/native.go)
---

# Phase 3: Move `ImageSize` and `WorkerReadiness` into `Decision.Extensions`

## Overview
Remove the image-specific fields from `router.Decision`. They move into one `Extensions["images"]` object, which Phase 4 extends with `job_id`. `Decision.MarshalJSON` still writes `image_size` and `worker_readiness`, so `/_router/test-route` and `rules_config` output keep their keys. Non-private image events now record `size` and `worker_readiness` in telemetry; this is new data, noted in the release notes.

## Tests (write first)
- [x] `TestImagesExtensionOnDecision`: a routed image decision carries `Extensions["images"].size`; queueing uses it.
- [x] `TestDecisionJSONKeepsImageKeys`: `json.Marshal(decision)` still has `image_size` and `worker_readiness`.
- [x] A text decision has no `images` extension.
- [x] Phase 1 tests pass unchanged.

## Files
- **Modify:** `internal/router/router.go` (drop `ImageSize` and `WorkerReadiness`; `MarshalJSON`; `imagesExtension` get and merge helpers, temporary until Phase 7)
- **Modify:** `internal/router/worktype.go` (write the extension through the merge helper)
- **Modify:** `internal/ingress/native.go` (`queueImage` reads the size from the extension)
- **Modify:** `cmd/harness-router/rules_config.go` (`worker_readiness` from the extension)
- **Modify:** `internal/router/worktype_test.go`

## Steps
1. Write the failing tests.
2. The helper merges keys into the one `images` object; it never overwrites the object.
3. Replace each field use; the compiler finds them all.

## Success Criteria
- [x] Router, ingress and CLI tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/router) && grep -q -- '--- PASS: TestImagesExtensionOnDecision' <<<"$out" && grep -q -- '--- PASS: TestDecisionJSONKeepsImageKeys' <<<"$out" && make test`

## Risks
- `Decision.Extensions` is sanitized only at record time → the helper writes valid JSON; a test checks that the recorded event keeps it.
