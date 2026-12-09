---
phase: 11
title: "require-process-origin"
status: pending
priority: P1
effort: "4h"
depends_on: [10]
---

# Phase 11: Refuse third-party entries the process host did not build

## Overview
Design non-goal: no third-party Go code runs in the router process. Make the loader enforce it. `checkEntries` refuses a third-party entry whose `Origin` is not `loader.ProcessOrigin`. Go cannot limit who calls a constructor, so a source test enforces that only `internal/kernel/process` and its `processtest` name `loader.ProcessOrigin`.

D1's tests used linked plugins at the third-party tier. Move them to `processtest`, which runs the same plugin through the real protocol over in-memory pipes.

## Tests (write first)
- [ ] `TestThirdPartyNeedsProcessOrigin`: a hand-built third-party entry is refused; a `process` entry and a `processtest` entry load.
- [ ] `TestProcessOriginNamedOnlyByProcess` (in `loader_test.go`, using `go/parser` over the repository): no other package names `loader.ProcessOrigin`.
- [ ] D1's host, router and `cmd` tests pass after the move to `processtest`.

## Files
- **Modify:** `internal/kernel/loader/loader.go`
- **Modify:** `internal/kernel/loader/loader_test.go`
- **Modify:** `internal/kernel/host/voter_test.go`
- **Modify:** `cmd/harness-router/live_voter_test.go`
- **Modify:** `cmd/harness-router/plugin_command_test.go`

## Steps
1. Write the failing test.
2. Move the D1 tests; their assertions do not change.

## Success Criteria
- [ ] Loader, host and `cmd` tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestThirdPartyNeedsProcessOrigin|TestProcessOriginNamedOnlyByProcess)$' ./internal/kernel/loader) && grep -q -- '--- PASS: TestThirdPartyNeedsProcessOrigin' <<<"$out" && grep -q -- '--- PASS: TestProcessOriginNamedOnlyByProcess' <<<"$out" && make test`

## Risks
- `loader` importing `process` would create a cycle → `loader` owns the `Origin` type and never imports `process`; the source test, not the type system, keeps others out.
