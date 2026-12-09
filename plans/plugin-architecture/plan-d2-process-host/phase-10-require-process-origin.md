---
phase: 10
title: "require-process-origin"
status: pending
priority: P1
effort: "4h"
depends_on: [9]  # also D1 Phase 10
---

# Phase 10: Refuse third-party entries the process host did not build

## Overview
`checkEntries` refuses a third-party entry whose `Origin` is not `loader.ProcessOrigin`. D1's tests used linked plugins at the third-party tier; move them to `processtest`, which runs the same plugin through the real protocol over in-memory pipes. Their assertions do not change.

## Tests (write first)
- [ ] `TestThirdPartyNeedsProcessOrigin`: a hand-built third-party entry is refused; `process` and `processtest` entries load.
- [ ] D1's host and `cmd` tests pass after the move.

## Files
- **Modify:** `internal/kernel/loader/loader.go`
- **Modify:** `internal/kernel/loader/loader_test.go`
- **Modify:** `internal/kernel/host/voter_test.go`
- **Modify:** `cmd/harness-router/live_voter_test.go`
- **Modify:** `cmd/harness-router/plugin_command_test.go`

## Steps
1. Write the failing test.
2. Move the D1 tests to `processtest`.

## Success Criteria
- [ ] Loader, host and `cmd` tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestThirdPartyNeedsProcessOrigin$' ./internal/kernel/loader) && grep -q -- '--- PASS: TestThirdPartyNeedsProcessOrigin' <<<"$out" && make test`

## Risks
- Another D1 test file uses a third-party linked plugin → `make test` fails on it; move it in this phase and say so in the pull request.
