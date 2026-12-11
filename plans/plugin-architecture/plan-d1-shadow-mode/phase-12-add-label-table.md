---
phase: 12
title: "add-label-table"
status: completed
priority: P2
effort: "4h"
depends_on: [1]
---

# Phase 12: Add one language-neutral label table

## Overview
The label table exists twice today: in `internal/kernel/broker/labels.go` and in `sdk/go/testkit/host.go`, kept equal by `TestLabelTableParity`. TypeScript and Python would add two more copies. Write the rules once, in `sdk/conformance/v0.1/labels.json`:
- each label's grant;
- `private` needs `local-verified`;
- the third-party tier never holds `private` (Phase 1);
- a full truth table of tier × grants × locality × label → allowed.

A new `sdk/go/labels` package reads it from the embedded assets and exposes `Holds(tier, grants, locality, label) bool`. Phase 13 moves the broker and the Go `testkit` onto it. D4 Phases 5 and 8 run the same truth table in TypeScript and Python.

## Tests (write first)
- [ ] `TestLabelsTruthTable`: `sdk/go/labels` answers every row of `labels.json`.
- [ ] `TestLabelsTableComplete`: every tier × grant set × locality × label combination has exactly one row.

## Files
- **Create:** `sdk/conformance/v0.1/labels.json`
- **Create:** `sdk/go/labels/labels.go`
- **Create:** `sdk/go/labels/labels_test.go`

Generated, not counted: the copy under `sdk/go/internal/assets/conformance/`.

## Steps
1. Write the failing tests.
2. Keep the kernel exception (the kernel holds every label) out of the shared table; it stays in the broker.

## Success Criteria
- [ ] `sdk/go` tests pass; `codegen -check` passes.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(cd sdk/go && GOWORK=off go test -mod=readonly -count=1 -v ./labels) && grep -q -- '--- PASS: TestLabelsTruthTable' <<<"$out" && grep -q -- '--- PASS: TestLabelsTableComplete' <<<"$out" && GOWORK=off go run -mod=readonly ./sdk/tools/codegen -schema sdk/schema -conformance sdk/conformance -out sdk/go -check && make test`

## Risks
- `sdk/go/labels` is public API from the next tag → it exposes only `Holds` and the grant names.
