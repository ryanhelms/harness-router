---
phase: 12
title: "move-job-id-to-extensions"
status: pending
priority: P1
effort: "4h"
depends_on: [9, 10]
---

# Phase 12: Move `Event.JobID` into `Event.Extensions` and cap extensions

## Overview
Move `telemetry.Event.JobID` to `Extensions["images"].job_id`. Old rows keep loading through a legacy read path. Also add the cap on the number of extension namespaces per event that Plan B left open. `NativeResult.JobID` stays: it is native-turn v1 wire format. Depends on Phase 10 because both edit `ingress/native.go`.

## Tests (write first)
- [ ] An old row with a top-level `"job_id"` loads with `Extensions["images"].job_id` set.
- [ ] A new image event stores the job ID only in the extension; the dashboard trace view shows "Job id" for old and new rows.
- [ ] An event with more than 16 extension namespaces keeps the first 16 by sorted key and lists the rest in `DroppedExtensions`; other events are unaffected.
- [ ] Phase 1 tests pass unchanged.

## Files
- **Modify:** `internal/telemetry/event.go` (drop `JobID`; `UnmarshalJSON` maps legacy `job_id`; `MaxExtensions = 16` in `SanitizeExtensions`)
- **Create:** `internal/telemetry/event_test.go`
- **Modify:** `internal/ingress/native.go` (`queueImage` writes the extension)
- **Modify:** `internal/ui/public/app.js` (read `e.extensions?.images?.job_id`, falling back to `e.job_id`)

## Steps
1. Write the failing tests, including an old-row fixture.
2. Implement the legacy mapping in `Event.UnmarshalJSON` without recursion (alias type).
3. Add the cap in `SanitizeExtensions`, which `Store.Record` already calls.

## Success Criteria
- [ ] Telemetry, ingress and UI tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/telemetry ./internal/ingress ./internal/ui && make test`

## Risks
- SQL reading `$.job_id` would miss new rows → `grep -n job_id internal/telemetry` found only the struct tag and a test fixture when this plan was written; check again before the change.
