---
phase: 6
title: "record-shadow-votes"
status: pending
priority: P2
effort: "4h"
depends_on: [5]
---

# Phase 6: Record shadow votes and report agreement

## Overview
Store each shadow result in a new `shadow_votes` table in the telemetry store: request ID, time, plugin ID and identity, question kind, live verdict, shadow verdict, agreement, latency and error code. No prompt text, rule text or work-type metadata. Add `stats shadow`: per plugin, the agreement rate, error rate, p95 latency, call count and queue drops, over a time window.

## Tests (write first)
- [ ] `TestShadowVoteStored`: a stored row has every field and no column holds the prompt (the test prompt is a unique marker string searched for in the whole database file).
- [ ] `TestStatsShadowSummary`: agreement, error rate and p95 over fixed rows.
- [ ] `stats shadow` is a known operation; an unknown plugin gives an empty summary, not an error.

## Files
- **Create:** `internal/telemetry/shadow.go` (`RecordShadow`, `ShadowSummary`)
- **Create:** `internal/telemetry/shadow_test.go`
- **Modify:** `internal/telemetry/store.go` (create the table with the others)
- **Modify:** `internal/operation/operation.go` (`stats` gains `shadow`)
- **Modify:** `internal/ingress/observation.go` (answer `stats shadow`)

## Steps
1. Write the failing tests.
2. Use the store's existing `CREATE TABLE IF NOT EXISTS` path; old databases gain the table on open.

## Success Criteria
- [ ] Telemetry and ingress tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestShadowVoteStored|TestStatsShadowSummary)$' ./internal/telemetry) && grep -q -- '--- PASS: TestShadowVoteStored' <<<"$out" && grep -q -- '--- PASS: TestStatsShadowSummary' <<<"$out" && make test`

## Risks
- The table grows without bound → cap it at 100 000 rows, deleting the oldest first; a test inserts past the cap.
