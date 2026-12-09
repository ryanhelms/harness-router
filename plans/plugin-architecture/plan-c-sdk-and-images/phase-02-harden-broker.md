---
phase: 2
title: "harden-broker"
status: pending
priority: P1
effort: "4h"
depends_on: []
---

# Phase 2: Harden the broker

## Overview
Close the gaps Plan B left before any plugin handler runs on the hot path: panics, handlers that ignore the deadline, a blocking span consumer, and the missing grant for `workspace-path`.

## Tests (write first)
- [ ] A handler that panics yields `Reply.Err` wrapping `ErrPanic` and an `OutcomePanic` span. Later contributors still run, and the router does not crash.
- [ ] A handler that ignores `ctx` and sleeps past the deadline: `Call` returns within the deadline plus 5 ms, and the reply is `OutcomeDeadline`.
- [ ] A late reply from that handler is dropped and never written into `replies`.
- [ ] An `onSpan` that blocks forever does not slow `Call`: spans go through a bounded buffer, and a full buffer drops spans and counts them (`Broker.DroppedSpans()`).
- [ ] `workspace-path` is delivered only to a contributor holding `workspace.read`.
- [ ] `TestBrokerLatencyBudget` still passes.

## Files
- **Modify:** `internal/kernel/broker/broker.go` (recover; run each handler in a goroutine and `select` on `ctx.Done()`; span queue)
- **Modify:** `internal/kernel/broker/labels.go` (`WorkspaceRead Grant = "workspace.read"`, `ErrPanic`, `OutcomePanic`)
- **Create:** `internal/kernel/broker/spans.go` (bounded span queue, drop counter, `Close`)
- **Modify:** `internal/kernel/broker/broker_test.go`

## Steps
1. Write the failing tests.
2. Add `WorkspacePath: WorkspaceRead` to `labelGrants`.
3. Wrap the handler call in a goroutine with `recover`. Return on `ctx.Done()` and leave the goroutine to finish. Document that an in-process handler which ignores `ctx` leaks until it returns.
4. Replace the direct `onSpan` call with a queue drained by one goroutine.

## Success Criteria
- [ ] Broker tests pass with `-race`; the median latency stays under 1 ms.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/kernel/broker && GOWORK=off go test -mod=readonly -run TestBrokerLatencyBudget -count=1 ./internal/kernel/broker && make test`

## Risks
- The goroutine per call adds latency → measure it in the existing benchmark. Fall back to a direct call when `ctx` has no deadline.
- Size limits are not added: in-process calls pass Go values. Plan D adds them at the wire.
