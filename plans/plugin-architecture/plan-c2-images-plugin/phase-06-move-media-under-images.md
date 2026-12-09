---
phase: 6
title: "move-media-under-images"
status: completed
priority: P1
effort: "1d"
depends_on: [4, 5]
---

# Phase 6: Move `internal/media` under the images plugin

## Overview
`git mv internal/media internal/plugins/private/images/media`, then cut `media`'s imports of `internal/config`. This is mechanical but touches more than five files: every `media` file plus every file that imports it. Keep it free of behaviour changes. `config.init()` keeps registering ming and flux3 until Phase 11.

## Tests (write first)
- [ ] `TestMediaHasNoKernelImports`: `go list -deps` of the moved package, including test imports, contains no `internal/config`, `internal/ingress` or `internal/telemetry`.
- [ ] The moved tests pass. `managed_jobs_test.go`, `flux3_worker_test.go` and `warm_live_test.go` are converted to `media`'s own types. `native_submission_test.go` keeps its kernel imports until Phase 10 moves it to `cmd`; it is the only exception.
- [ ] Phase 1 tests pass with only `images_fixture_test.go` changed.

## Files
- **Move:** `internal/media/*` → `internal/plugins/private/images/media/` (git mv, history kept)
- **Create:** `internal/plugins/private/images/media/models.go` (`MingModelID`, `Flux3ModelID`, wire models, `WorkerCapability` replacing `config.ImageWorkerCapability`, a local atomic write replacing `config.Atomic`)
- **Modify (convert to `media` types):** `media/managed_jobs_test.go`, `media/flux3_worker_test.go`, `media/warm_live_test.go`
- **Modify (imports only):** `internal/ingress/{server,native,observation,operations}.go`, `internal/ui/{server,jobs}.go`, `cmd/harness-router/{images,config_command}.go`, `internal/ingress/observation_acceptance_test.go`, `internal/ui/job_receipt_test.go`, `cmd/harness-router/images_fixture_test.go`
- **Modify:** `cmd/harness-router/plugins.go` (pass `media`'s descriptors to `config.RegisterGeneratorModel`; identical to `init()`'s, so it is a no-op until Phase 11)

## Steps
1. `git mv` in one commit with only import fixes.
2. In a second commit, add `models.go`, convert the three tests, and remove the `config` imports. `media` still imports the root `bundle` package for worker scripts; Phase 14 allowlists that.
3. Keep the `config` constants as aliases, so `router/worktype.go` compiles until Phase 7.

## Success Criteria
- [ ] `internal/media` no longer exists; all tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && test ! -d internal/media && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/plugins/...) && grep -q -- '--- PASS: TestMediaHasNoKernelImports' <<<"$out" && make test`

## Risks
- Collisions with parallel branches → no other phase runs in this wave.
