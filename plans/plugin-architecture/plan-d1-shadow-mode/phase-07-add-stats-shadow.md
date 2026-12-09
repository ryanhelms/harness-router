---
phase: 7
title: "add-stats-shadow"
status: pending
priority: P2
effort: "4h"
depends_on: [6]
---

# Phase 7: Report shadow agreement with `stats shadow`

## Overview
Add the action `stats shadow`. It is scoped to the calling workspace (`cwd_key`), as `stats traces` is. For each plugin over a time window it reports:
- the agreement rate and the error rate;
- the p95 latency and the call count;
- the queue drops, read from the router's in-memory counter.

`doctor` (Phase 11) and `plugin verify` (Phase 9) show the same numbers. The MCP tool list does not change in D.

## Tests (write first)
- [ ] `TestStatsShadowSummary`: agreement, error rate and p95 over fixed rows.
- [ ] `TestStatsShadowScoped`: rows from another workspace are not counted.
- [ ] An unknown plugin gives an empty summary, not an error.

## Files
- **Modify:** `internal/operation/operation.go` (`stats` gains `shadow`)
- **Modify:** `internal/ingress/observation.go` (answer `stats shadow`)
- **Create:** `internal/ingress/shadow_stats_test.go`

## Steps
1. Write the failing tests.
2. Reuse the workspace scoping that `stats traces` uses; do not add a second one.

## Success Criteria
- [ ] Ingress and operation tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestStatsShadow' ./internal/ingress) && grep -q -- '--- PASS: TestStatsShadowSummary' <<<"$out" && grep -q -- '--- PASS: TestStatsShadowScoped' <<<"$out" && make test`

## Risks
- A later MCP tool forgets the workspace scope → the scoped test runs through the operation path MCP would use.
