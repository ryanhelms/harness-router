---
phase: 4
title: "add-restart-budget"
status: pending
priority: P1
effort: "4h"
depends_on: [3]
---

# Phase 4: Add the restart budget and quarantine

## Overview
Supervise each process plugin:
- A crash, a hang past the call deadline (the host kills the process) or a protocol error counts as one failure.
- After 3 failures in 10 minutes the plugin is quarantined. Its contributions answer `unavailable` without starting a process, until the user runs `plugin enable <id>` (Phase 10) or installs a new pin.
- At most 4 calls are in flight per plugin; more answer `unavailable`.
- A quarantined voter drops out of shadow and live voting. Routing continues as if it were not installed.

## Tests (write first)
- [ ] `TestQuarantineAfterRepeatedCrashes`: a plugin that exits on every call is quarantined after the third failure and is not started again.
- [ ] `TestHangKilled`: a plugin that never answers is killed at the deadline; the process is gone.
- [ ] `TestInFlightLimit`: the fifth concurrent call answers `unavailable` at once.
- [ ] `TestQuarantinedVoterSkipped`: routing with a quarantined live voter matches routing without it.

## Files
- **Create:** `internal/kernel/process/supervise.go`
- **Create:** `internal/kernel/process/supervise_test.go`
- **Modify:** `internal/kernel/process/host.go`

## Steps
1. Write the failing tests.
2. Quarantine state is kept in memory and in the install record, so `doctor` shows it after a restart.

## Success Criteria
- [ ] Process tests pass with `-race`; no process outlives its test.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestQuarantine|TestHangKilled|TestInFlightLimit)' ./internal/kernel/process) && grep -q -- '--- PASS: TestQuarantineAfterRepeatedCrashes' <<<"$out" && grep -q -- '--- PASS: TestHangKilled' <<<"$out" && make test`

## Risks
- A slow machine trips the budget → the window and count are constants with one test each; memory and CPU limits come with the sandbox launcher (Phase 6).
