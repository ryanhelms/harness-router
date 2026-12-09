---
phase: 11
title: "reload-rollout-and-doctor"
status: pending
priority: P2
effort: "4h"
depends_on: [10]
---

# Phase 11: Re-read rollout on `reload` and show it in `doctor`

## Overview
The daemon reads `rollout.json` at start. The `reload` callback in `cmd/harness-router/main.go`, which `watchChanges` calls, now re-reads it too. So promoting or demoting a plugin needs no restart; enabling or disabling one still does. `doctor` gains a plugin section: each plugin's tier, identity, mode, workspaces and shadow agreement.

## Tests (write first)
- [ ] `TestReloadRereadsRollout`: after `plugin promote` and `reload`, the next turn in the workspace uses the live voter, without a restart.
- [ ] `TestDoctorShowsRollout`: `doctor --json` lists the mode and workspaces.

## Files
- **Modify:** `cmd/harness-router/main.go` (reload callback; `doctor`)
- **Create:** `cmd/harness-router/rollout_reload_test.go`

## Steps
1. Write the failing tests.
2. A malformed file on reload puts every plugin in shadow and logs why; the daemon keeps running.

## Success Criteria
- [ ] `cmd` tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestReloadRereadsRollout|TestDoctorShowsRollout)$' ./cmd/harness-router) && grep -q -- '--- PASS: TestReloadRereadsRollout' <<<"$out" && grep -q -- '--- PASS: TestDoctorShowsRollout' <<<"$out" && make test`

## Risks
- A reload races a turn → the voter list is swapped atomically; a turn uses one list from start to end.
