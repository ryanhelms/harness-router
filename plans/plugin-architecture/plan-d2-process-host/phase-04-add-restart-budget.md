---
phase: 4
title: "add-restart-budget"
status: pending
priority: P1
effort: "1d"
depends_on: [3]
---

# Phase 4: Add the restart budget and quarantine

## Overview
Supervise each process plugin:
- **Failures:** one failure per process incarnation: a crash, a protocol error, or a process that stays unresponsive past a grace period. Refusals the host makes before writing (labels, size) are not failures.
- **Deadlines:** on a call deadline the host abandons the call first. It kills the process only if the process is still unresponsive after a grace period of one more deadline.
- **Quarantine:** after 3 failures in 10 minutes the plugin is quarantined. Its contributions answer `unavailable` without starting a process.
- **Restarts:** a live voter is restarted in the background, never on a turn; until it is ready its calls answer `unavailable`.
- **Concurrency:** at most 4 calls are in flight per plugin; more answer `unavailable` and are not failures.
- A quarantined voter drops out of shadow and live voting; routing continues as if it were not installed.

Quarantine is stored in a daemon-owned file, `<home>/plugins/quarantine.json` (mode 0600, temp file and rename under an exclusive `flock`). It is separate from `installed.json`, so the daemon and the CLI never rewrite the same file. D2 Phase 8 adds `plugin unquarantine` and re-reads the file on `reload`.

## Tests (write first)
- [ ] `TestQuarantineAfterRepeatedCrashes`: a plugin that exits on every call is quarantined after its third crashed incarnation and is not started again.
- [ ] `TestOneFailurePerIncarnation`: a hang with 4 calls in flight counts once.
- [ ] `TestDeadlineAbandonsBeforeKill`: a slow answer past the deadline abandons the call; the process is killed only after the grace period.
- [ ] `TestRefusalsAreNotFailures`: label and size refusals never move the counter.
- [ ] `TestLiveRestartInBackground`: after a crash, the next live call answers `unavailable` at once and does not wait for the restart.
- [ ] `TestQuarantinePersisted`: quarantine survives a host restart through `quarantine.json`.

## Files
- **Create:** `internal/kernel/process/supervise.go`
- **Create:** `internal/kernel/process/quarantine.go` (`quarantine.json`)
- **Create:** `internal/kernel/process/supervise_test.go`
- **Modify:** `internal/kernel/process/host.go`

## Steps
1. Write the failing tests.
2. Window, count and grace are constants, each with one test.

## Success Criteria
- [ ] Process tests pass with `-race`; no process outlives its test.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestQuarantine|TestOneFailurePerIncarnation|TestDeadlineAbandonsBeforeKill|TestRefusalsAreNotFailures|TestLiveRestartInBackground)' ./internal/kernel/process) && grep -q -- '--- PASS: TestQuarantineAfterRepeatedCrashes' <<<"$out" && grep -q -- '--- PASS: TestOneFailurePerIncarnation' <<<"$out" && grep -q -- '--- PASS: TestDeadlineAbandonsBeforeKill' <<<"$out" && grep -q -- '--- PASS: TestQuarantinePersisted' <<<"$out" && make test`

## Risks
- A slow machine trips the budget → failures count per incarnation, not per call; memory and CPU limits come with the sandbox launcher (D3 Phase 1).
