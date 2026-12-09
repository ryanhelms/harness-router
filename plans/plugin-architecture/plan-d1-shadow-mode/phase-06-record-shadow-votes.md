---
phase: 6
title: "record-shadow-votes"
status: pending
priority: P2
effort: "4h"
depends_on: [5]
---

# Phase 6: Store shadow votes

## Overview
Store each shadow result in a new `shadow_votes` table in the telemetry store. A row holds:
- the request ID and time;
- `cwd_key`, the same workspace key the `events` table uses, so the stats can be scoped per workspace;
- the plugin ID and identity, and the question kind;
- the live verdict, the shadow verdict and whether they agree;
- the latency and the error code.

No prompt text, rule text or work-type metadata is stored. `cmd` connects Phase 5's sink to `telemetry.RecordShadow`. Queue drops stay as a counter in router memory, not in the table.

## Tests (write first)
- [ ] `TestShadowVoteStored`: a stored row has every field, including `cwd_key`. No column holds the prompt: the test prompt is a unique marker string, searched for in the whole database file.
- [ ] `TestShadowVoteCap`: the table holds at most 100 000 rows; inserting past the cap deletes the oldest first.
- [ ] `TestShadowSinkWired`: a daemon built by `cmd` with a fake shadow voter records one row per shadow call.

## Files
- **Create:** `internal/telemetry/shadow.go` (`RecordShadow`, `ShadowSummary`)
- **Create:** `internal/telemetry/shadow_test.go`
- **Modify:** `internal/telemetry/store.go` (create the table beside the others)
- **Modify:** `cmd/harness-router/plugins.go` (the sink writes to the store)

## Steps
1. Write the failing tests.
2. Use the store's existing `CREATE TABLE IF NOT EXISTS` path, so old databases gain the table when they open.

## Success Criteria
- [ ] Telemetry and `cmd` tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestShadowVoteStored|TestShadowVoteCap|TestShadowSinkWired)$' ./internal/telemetry ./cmd/harness-router) && grep -q -- '--- PASS: TestShadowVoteStored' <<<"$out" && grep -q -- '--- PASS: TestShadowVoteCap' <<<"$out" && grep -q -- '--- PASS: TestShadowSinkWired' <<<"$out" && make test`

## Risks
- A write on every shadow call adds disk work → it happens on the shadow worker, never on the turn.
