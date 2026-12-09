---
phase: 8
title: "add-broker"
status: completed
priority: P1
effort: "1d"
depends_on: [7]
---

# Phase 8: Add the broker

## Overview
Add the broker every cross-plugin call will use: label and grant checks, deadline propagation, nesting cap, reply validation and a latency budget. Plan B uses stubs for what later plans supply: a `Validator` function in place of contract schemas (Plan C) and caller-supplied `Locality` in place of sandbox verification (Plan D).

## Tests
- [ ] A `private`-labelled call is refused (`ErrLabelDenied`) for a contributor without `prompt.private` or with `Locality` other than `LocalVerified`.
- [ ] A `prompt`-labelled call is refused for a contributor without `prompt.read`.
- [ ] A nested call receives the caller's remaining deadline.
- [ ] A fifth nesting level returns `ErrDepth`.
- [ ] A reply rejected by the slot's `Validator` returns `ErrReplyInvalid`.
- [ ] An owner cannot pass a label it does not hold.
- [ ] `TestBrokerLatencyBudget`: median in-process call overhead under 1 ms over 1,000 calls.

## Files
- **Create:** `internal/kernel/broker/broker.go`
- **Create:** `internal/kernel/broker/labels.go` (`Label`, `Grant`, `Locality`, errors)
- **Create:** `internal/kernel/broker/broker_test.go`
- **Create:** `internal/kernel/broker/broker_bench_test.go`

## Steps
1. Write the failing tests above.
2. Implement `Call(ctx, caller, slotID, labels, req) (resp, error)` over the Phase 7 registry.
3. Track depth and caller grants in the context.
4. Record a span-shaped struct per call (plugin, slot, latency, outcome) for tracing in Plan D.

## Success Criteria
- [ ] Broker tests pass with `-race`; the latency test passes.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/kernel/broker && GOWORK=off go test -mod=readonly -run TestBrokerLatencyBudget -count=1 ./internal/kernel/broker && make test`

## Risks
- Latency test flakes under load → assert the median, not the maximum.
