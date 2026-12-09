---
phase: 3
title: "wire-sandbox-shim"
status: pending
priority: P1
effort: "4h"
depends_on: [2]  # also D2 Phase 3 (process host_test.go)
---

# Phase 3: Dispatch the shim in every binary that launches, and test on macOS in CI

## Overview
Any binary that starts a sandboxed process must handle `__sandbox-exec` before anything else:
- `cmd/harness-router/main.go` calls `sandbox.MaybeRunShim()` first.
- New `TestMain`s call it first in `cmd/harness-router` and `internal/kernel/process`. D4 Phase 2 adds one to `internal/kernel/conformance`, and D2 Phase 7 to `internal/kernel/install`.

Add `make test-sandbox`, which runs `GOWORK=off go test -mod=readonly -race` on `./internal/kernel/sandbox`, `./internal/kernel/process` and `./cmd/harness-router -run 'Confine|ThirdPartyVoterExit|Installed'`. Add a `macos-latest` CI job that runs `make test-sandbox`. On `ubuntu-latest` the existing job runs it too, with `CI=true`, so Linux-only tests may not skip.

## Tests (write first)
- [ ] `TestShimDispatchedInMain`: running the built router binary as `__sandbox-exec -- /usr/bin/true` exits 0.
- [ ] `TestShimDispatchedInTests`: in `process` and `cmd`, a launch through `sandbox.Command` works from the test binary.

## Files
- **Modify:** `cmd/harness-router/main.go`
- **Create:** `cmd/harness-router/main_test.go` (`TestMain`; `TestShimDispatchedInMain` builds the binary with `GOWORK=off CGO_ENABLED=0 go build -mod=readonly`)
- **Modify:** `internal/kernel/process/host_test.go` (`TestMain` calls the shim first)
- **Modify:** `Makefile` (`test-sandbox`)
- **Modify:** `.github/workflows/ci.yml` (`macos-latest` job; `make test-sandbox` on Linux)

## Steps
1. Write the failing tests.
2. Every `go` command in CI and in `TestMain` builds passes `GOWORK=off` and `-mod=readonly`; the repository's `vendor/` folder breaks the default.

## Success Criteria
- [ ] Both CI jobs pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestShimDispatched' ./cmd/harness-router ./internal/kernel/process) && grep -q -- '--- PASS: TestShimDispatchedInMain' <<<"$out" && grep -q -- '--- PASS: TestShimDispatchedInTests' <<<"$out" && make test-sandbox && make test`

## Risks
- macOS runner minutes cost more → the job runs only `make test-sandbox`.
