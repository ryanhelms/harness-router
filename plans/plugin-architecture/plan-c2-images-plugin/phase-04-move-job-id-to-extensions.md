---
phase: 4
title: "move-job-id-to-extensions"
status: completed
priority: P1
effort: "4h"
depends_on: [3]
---

# Phase 4: Move `Event.JobID` into `Extensions` and set the private-turn policy

## Overview
Move `telemetry.Event.JobID` into `Extensions["images"].job_id`. Old rows keep loading, and trace output keeps a top-level `job_id`. Decide what plugins may record on private turns. `decisionEvent` (`internal/ingress/server.go`) drops all extensions for private decisions and defers the policy to Plan C. The policy: on a private turn, a namespace may record only non-content identifiers that the kernel allowlists. Today the allowlist is one key, `images.job_id`. Also add the cap on extension namespaces per event that Plan B left open. `NativeResult.JobID` stays: it is native-turn v1 wire format.

## Tests (write first)
- [ ] `TestLegacyJobIDLoads`: an old row with a top-level `"job_id"` loads with `Extensions["images"].job_id` set.
- [ ] `TestTraceKeepsTopLevelJobID`: `Event.MarshalJSON` writes top-level `job_id` from the extension, so `stats traces` and the MCP tool `get_traces` keep it.
- [ ] `TestPrivateImageEventKeepsOnlyJobID`: a private image event records `images.job_id` and nothing else from any extension.
- [ ] `TestExtensionCap`: an event with more than 16 namespaces keeps the first 16 by sorted key and lists the rest in `DroppedExtensions`.
- [ ] Phase 1 tests pass unchanged; the dashboard trace view shows "Job id" for old and new rows.

## Files
- **Modify:** `internal/telemetry/event.go` (drop `JobID`; `UnmarshalJSON` maps legacy `job_id`; `MarshalJSON` emits it; `MaxExtensions = 16`)
- **Create:** `internal/telemetry/event_test.go`
- **Modify:** `internal/ingress/server.go` (`decisionEvent` applies the private allowlist; replace the "until Plan C" comment with the policy)
- **Modify:** `internal/ingress/native.go` (`queueImage` merges `job_id` into the `images` extension)
- **Modify:** `internal/ui/public/app.js` (read `e.extensions?.images?.job_id`, falling back to `e.job_id`)
- **Modify:** `plans/plugin-architecture/decisions.md` (the private-turn extension policy, if review changed it)

## Steps
1. Write the failing tests, including an old-row fixture.
2. Implement the legacy mapping in `Event.UnmarshalJSON` with an alias type, to avoid recursion.
3. Keep the allowlist in the kernel (`ingress`), not in the plugin.

## Success Criteria
- [ ] Telemetry, ingress, UI and Phase 1 tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/telemetry ./internal/ingress) && grep -q -- '--- PASS: TestLegacyJobIDLoads' <<<"$out" && grep -q -- '--- PASS: TestPrivateImageEventKeepsOnlyJobID' <<<"$out" && grep -q -- '--- PASS: TestExtensionCap' <<<"$out" && make test`

## Risks
- SQL reading `$.job_id` misses new rows → when this plan was written, `grep -n job_id internal/telemetry` found only the struct tag and a test fixture; check again before the change.
