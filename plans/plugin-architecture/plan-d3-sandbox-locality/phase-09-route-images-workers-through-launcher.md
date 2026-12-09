---
phase: 9
title: "route-images-workers-through-launcher"
status: pending
priority: P1
effort: "1d"
depends_on: [8]
---

# Phase 9: Start images workers only through the kernel launcher

## Overview
Today `media/worker.go` runs `/usr/bin/sandbox-exec -f <home>/media/<name>.sb ...`, checks that the `.sb` file exists, and `media/warm.go` rewrites that command's arguments. The `.sb` file comes from `scripts/ming-sandbox.py`, starts from `(allow default)`, and stays user-editable. Now:
- **Launcher:** media defines its own `Spec` (argv, dir, env, read paths, write paths, extra files) and `Launcher func(ctx, Spec) (Process, error)`. `Process` is a small interface (`Start`, `Wait`, `StdinPipe`, `StdoutPipe`, `Kill`), so media no longer imports `os/exec`. `cmd` sets `Deps.Launcher` (Phase 8).
- **Profile:** `cmd` adapts the spec to `sandbox.Command` with `DenyNetwork` set. The kernel composes the worker profile with Phase 1's deny-by-default composer and a mach allow list limited to the Metal services MLX needs. The `.sb` file is no longer read or required.
- **Warm:** `warm.go` passes its extra arguments through the spec instead of editing `cmd.Args`.
- **Lock:** the GPU lease lock is a regular-file extra file.

No locality changes yet: Phase 11 does that.

## Tests (write first)
- [ ] `TestWorkerUsesLauncher` and `TestWarmUsesLauncher` (in `flux3_worker_test.go`, replacing its `sandbox-exec` argv checks): a recording launcher receives the worker spec and the warm arguments; no `.sb` file is needed.
- [ ] `TestGPULeaseReleased`: the lease is released when the worker exits.
- [ ] `TestWorkerProfileComposed`: the composed profile starts with `(deny default)`, has no `lsopen` and allows no mach service outside the Metal list. On a Mac with the worker installed, a real worker starts under it; elsewhere that half skips with the reason.

## Files
- **Modify:** `internal/plugins/private/images/media/worker.go`
- **Modify:** `internal/plugins/private/images/media/warm.go`
- **Modify:** `internal/plugins/private/images/media/flux3_worker_test.go`
- **Modify:** `cmd/harness-router/plugins_images.go` (adapter; worker profile parts)
- **Modify:** `cmd/harness-router/images_test.go` (`TestWorkerProfileComposed`)

## Steps
1. Write the failing tests.
2. Keep the worker's environment and offline flags exactly as today.

## Success Criteria
- [ ] Images and `cmd` tests pass; the C2 characterization files are unchanged.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestWorkerUsesLauncher|TestWarmUsesLauncher|TestGPULeaseReleased)$' ./internal/plugins/private/images/media) && grep -q -- '--- PASS: TestWorkerUsesLauncher' <<<"$out" && grep -q -- '--- PASS: TestWarmUsesLauncher' <<<"$out" && grep -q -- '--- PASS: TestGPULeaseReleased' <<<"$out" && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestWorkerProfileComposed$' ./cmd/harness-router) && grep -q -- '--- PASS: TestWorkerProfileComposed' <<<"$out" && make test`

## Risks
- The Metal allow list is wrong and workers fail to start → the real-worker half of `TestWorkerProfileComposed` runs on the developer's Mac before merge (CI has no MLX); the list grows only by evidence from that run.
