---
phase: 4
title: "route-images-workers-through-launcher"
status: pending
priority: P1
effort: "1d"
depends_on: [3]  # also C2 Phase 14 (images registered and optional)
---

# Phase 4: Start images' workers only through the kernel launcher

## Overview
`media/worker.go` calls `exec.CommandContext("/usr/bin/sandbox-exec", "-f", <home>/media/<name>.sb, ...)`. `media/warm.go` reuses that command and rewrites its last arguments. Plugin code may not import `internal/kernel`, so `cmd` injects a launcher:
- `media` defines its own `Spec` (argv, dir, env, profile bytes, extra files) and a `Launcher func(ctx, Spec) (*exec.Cmd, error)`.
- `cmd/harness-router/plugins_images.go` adapts it to `sandbox.Command` (D2 Phase 6). The `.sb` file's bytes become `Profile`, so the kernel's `(deny network*)` is the last rule. The GPU lease lock is a regular-file extra file.
- `warm.go` passes its extra arguments through the spec instead of editing `cmd.Args` after the fact.
- Remove the `media/worker.go` exception from Phase 3's boundary test.

No locality changes yet: Phase 5 does that.

## Tests (write first)
- [ ] `TestWorkerUsesLauncher`: a recording launcher receives the worker spec with the `.sb` bytes; no other path starts a process.
- [ ] `TestWarmUsesLauncher`: the warm process's extra arguments are in the spec.
- [ ] `TestWorkerProfileDenyAppended` (darwin): a worker `.sb` that ends in `(allow network*)` still cannot connect.
- [ ] `TestPluginCodeSpawnsNothing` passes with no exceptions.

## Files
- **Modify:** `internal/plugins/private/images/media/worker.go`
- **Modify:** `internal/plugins/private/images/media/warm.go`
- **Modify:** `internal/plugins/private/images/media/worker_test.go`
- **Modify:** `cmd/harness-router/plugins_images.go` (inject the launcher)
- **Modify:** `packaging/import_boundary_test.go` (drop the exception)

## Steps
1. Write the failing tests.
2. Keep the worker's environment and offline flags exactly as today.

## Success Criteria
- [ ] Images, packaging and `cmd` tests pass; the C2 characterization files are unchanged.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestWorkerUsesLauncher|TestWarmUsesLauncher)$' ./internal/plugins/private/images/media) && grep -q -- '--- PASS: TestWorkerUsesLauncher' <<<"$out" && grep -q -- '--- PASS: TestWarmUsesLauncher' <<<"$out" && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestPluginCodeSpawnsNothing$' ./packaging) && grep -q -- '--- PASS: TestPluginCodeSpawnsNothing' <<<"$out" && make test`

## Risks
- The shim wrapper changes the worker's process tree, and the GPU lease is held through an inherited descriptor → a test checks that the lease is released when the worker exits.
