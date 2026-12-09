---
phase: 12
title: "consolidate-label-table"
status: pending
priority: P2
effort: "4h"
depends_on: [1]
---

# Phase 12: One language-neutral label table

## Overview
The label table exists twice today: in `internal/kernel/broker/labels.go` and in `sdk/go/testkit/host.go`, kept equal by `TestLabelTableParity`. TypeScript and Python would add two more copies. Move the rules into one file, `sdk/conformance/v0.1/labels.json`:
- each label's grant;
- `private` needs `local-verified`;
- the third-party tier never holds `private` (Phase 1);
- a full truth table of tier × grants × locality × label → allowed.

A new `sdk/go/labels` package reads it from the embedded assets. The kernel broker and the Go `testkit` both call it. The broker also keeps its own hard-coded check that the third-party tier never holds `private`, so one bad edit to the shared file cannot open the gate. `testkit.Holds(grants, loc, l)` keeps its signature (it answers for a private-tier plugin); a new `testkit.HoldsTier` takes the tier, so the change is additive. D4 Phases 5 and 8 run the same truth table in TypeScript and Python.

## Tests (write first)
- [ ] `TestLabelsTruthTable`: `sdk/go/labels` answers every row of `labels.json`.
- [ ] The broker and `testkit` tests, and `TestLabelTableParity`, pass unchanged.
- [ ] `TestBrokerPrivateGateHardCoded`: with a table that wrongly lets the third-party tier hold `private`, the broker still refuses it.
- [ ] The broker benchmark stays within its 1 ms budget with the table lookup.

## Files
- **Create:** `sdk/conformance/v0.1/labels.json`
- **Create:** `sdk/go/labels/labels.go`
- **Create:** `sdk/go/labels/labels_test.go`
- **Modify:** `internal/kernel/broker/labels.go` (delegate to `sdk/go/labels`)
- **Modify:** `sdk/go/testkit/host.go` (delegate; add `HoldsTier`; `Holds` unchanged)

Generated, not counted: the copy under `sdk/go/internal/assets/conformance/`.

## Steps
1. Write the failing test.
2. Keep the kernel exception (the kernel holds every label) in the broker, not in the shared table.

## Success Criteria
- [ ] Broker, host and `sdk/go` tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(cd sdk/go && GOWORK=off go test -mod=readonly -count=1 -v ./labels) && grep -q -- '--- PASS: TestLabelsTruthTable' <<<"$out" && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestLabelTableParity$' ./internal/kernel/host) && grep -q -- '--- PASS: TestLabelTableParity' <<<"$out" && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestBrokerPrivateGateHardCoded$' ./internal/kernel/broker) && grep -q -- '--- PASS: TestBrokerPrivateGateHardCoded' <<<"$out" && make test`

## Risks
- `sdk/go/labels` is public API from the next tag → it exposes only `Holds(tier, grants, locality, label) bool` and the grant names.
