---
phase: 8
title: "route-images-workers-through-launcher"
status: pending
priority: P1
effort: "2d"
depends_on: [7]  # also C2 Phase 14
---

# Phase 8: Start images workers only through the kernel launcher

## Overview
Today `media/worker.go` runs `/usr/bin/sandbox-exec -f <home>/media/<name>.sb ...`, and `media/warm.go` rewrites that command's arguments. The `.sb` file is built by `scripts/ming-sandbox.py` from `(allow default)` and stays user-editable. Plugin code may not import `internal/kernel`, so `cmd` injects what media needs:
- **Launcher:** media defines its own `Spec` (argv, dir, env, read paths, write paths, extra files) and `Launcher func(ctx, Spec) (Process, error)`. `Process` is a small interface: `Start`, `Wait`, `StdinPipe`, `StdoutPipe`, `Kill`. So media no longer imports `os/exec`.
- **Profile:** the kernel composes the worker profile from the spec, with Phase 1's deny-by-default composer, `DenyNetwork` set, and a mach allow list limited to what MLX needs (the Metal services, found by running a worker). The `.sb` file is no longer read; `install-ming.py` stops writing it.
- **Files helper:** the `x/sys/unix` file operations in `media/files_unix.go` move behind an injected interface, so the Phase 7 exception list ends empty.
- **Warm:** `warm.go` passes its extra arguments through the spec instead of editing `cmd.Args`.
- **Lock:** the GPU lease lock is a regular-file extra file.

No locality changes yet: Phase 9 does that.

## Tests (write first)
- [ ] `TestWorkerUsesLauncher` and `TestWarmUsesLauncher`: a recording launcher receives the worker spec and the warm arguments; no other path starts a process.
- [ ] `TestWorkerProfileComposed` (darwin): the composed profile starts with `(deny default)` and has no `lsopen`; a real worker start succeeds under it.
- [ ] `TestGPULeaseReleased`: the lease is released when the worker exits.
- [ ] `TestPluginCodeEscapeImports` passes with no exceptions.

## Files
- **Modify:** `internal/plugins/private/images/media/worker.go`
- **Modify:** `internal/plugins/private/images/media/warm.go`
- **Modify:** `internal/plugins/private/images/media/files_unix.go` (use the injected helper)
- **Modify:** `internal/plugins/private/images/plugin.go` (take the launcher and helper)
- **Modify:** `cmd/harness-router/plugins_images.go` (inject both; adapt to `sandbox.Command`)

Also touched, not counted: the exception list in `packaging/import_boundary_test.go` shrinks to empty, and `scripts/install-ming.py` drops the `.sb` step.

## Steps
1. Write the failing tests in the existing `media` and `cmd` test files.
2. Keep the worker's environment and offline flags exactly as today.

## Success Criteria
- [ ] Images, packaging and `cmd` tests pass; the C2 characterization files are unchanged.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestWorkerUsesLauncher|TestWarmUsesLauncher|TestGPULeaseReleased)$' ./internal/plugins/private/images/media) && grep -q -- '--- PASS: TestWorkerUsesLauncher' <<<"$out" && grep -q -- '--- PASS: TestWarmUsesLauncher' <<<"$out" && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestPluginCodeEscapeImports$' ./packaging) && grep -q -- '--- PASS: TestPluginCodeEscapeImports' <<<"$out" && make test`

## Risks
- The Metal allow list is wrong and workers fail to start → `TestWorkerProfileComposed` starts a real worker on the macOS job; the list grows only by evidence from that test.
- The phase is large → if it runs over, split the files helper into its own phase before this one.
