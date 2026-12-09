---
phase: 9
title: "add-process-origin"
status: pending
priority: P1
effort: "4h"
depends_on: [3]
---

# Phase 9: Mark entries the process host builds

## Overview
Design non-goal: no third-party Go code runs in the router process. Phase 10 makes the loader enforce it. This phase adds the marker without enforcing it yet:
- `loader.Entry` gains an `Origin` field; `loader.ProcessOrigin` is its only non-zero value.
- `process.Entry` and `processtest.Entry` set it.

Go cannot limit who uses an exported value, so a source test enforces that only `internal/kernel/process` and its `processtest` name `loader.ProcessOrigin`. `loader` owns the type and never imports `process`, so there is no import cycle.

## Tests (write first)
- [ ] `TestProcessEntriesHaveOrigin`: entries from `process` and `processtest` carry `ProcessOrigin`.
- [ ] `TestProcessOriginNamedOnlyByProcess` (in `loader_test.go`, using `go/parser` over the repository): no other package names `loader.ProcessOrigin`.

## Files
- **Modify:** `internal/kernel/loader/loader.go` (`Entry.Origin`, `ProcessOrigin`)
- **Modify:** `internal/kernel/loader/loader_test.go`
- **Modify:** `internal/kernel/process/host.go`
- **Modify:** `internal/kernel/process/processtest/processtest.go`

## Steps
1. Write the failing tests.
2. Nothing is refused yet, so D1's tests keep passing unchanged.

## Success Criteria
- [ ] Loader and process tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestProcessEntriesHaveOrigin|TestProcessOriginNamedOnlyByProcess)$' ./internal/kernel/loader ./internal/kernel/process) && grep -q -- '--- PASS: TestProcessEntriesHaveOrigin' <<<"$out" && grep -q -- '--- PASS: TestProcessOriginNamedOnlyByProcess' <<<"$out" && make test`

## Risks
- The source test misses an alias import → it resolves import names per file, not by string match.
