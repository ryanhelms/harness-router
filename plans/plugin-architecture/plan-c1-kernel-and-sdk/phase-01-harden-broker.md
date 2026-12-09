---
phase: 1
title: "harden-broker"
status: completed
priority: P1
effort: "1d"
depends_on: []
---

# Phase 1: Harden the broker and add targeted delivery

## Overview
Close the gaps Plan B left before any plugin handler runs on the hot path: panics, handlers that ignore the deadline, a blocking span consumer, and the missing grant for `workspace-path`. Add `CallPlugin`, which delivers to one named contributor of a slot. `Call` fans out to every contribution, so an Extend slot such as `kernel.generate` would hand every turn's prompt to every generator.

## Tests (write first)
- [ ] `TestCallPluginReachesOnlyNamed`: a slot with three contributors; `CallPlugin(ctx, caller, slot, "b", labels, req)` runs only `b`. An unknown or disabled plugin returns `ErrNoContributor`, and nothing runs.
- [ ] `CallPlugin` applies the same caller, depth, label and validator checks as `Call`: a `private` call to a contributor without `prompt.private` returns `ErrLabelDenied`, and the handler never sees `req`.
- [ ] `TestHandlerPanicIsContained`: a handler that panics yields `Reply.Err` wrapping `ErrPanic` and an `OutcomePanic` span; later contributors still run.
- [ ] `TestHandlerIgnoringDeadline`: a handler that ignores `ctx` and sleeps past the deadline. `Call` returns within the deadline plus 50 ms, and the reply is `OutcomeDeadline`. Its late reply is dropped.
- [ ] `TestBlockingSpanConsumer`: an `onSpan` that blocks forever does not slow `Call`. Spans go through a bounded buffer; a full buffer drops spans and counts them (`Broker.DroppedSpans()`).
- [ ] `workspace-path` is delivered only to a contributor holding `workspace.read`.
- [ ] `TestBrokerLatencyBudget` still passes.

## Files
- **Modify:** `internal/kernel/broker/broker.go` (`CallPlugin`; recover; run each handler in a goroutine and `select` on `ctx.Done()`; span queue)
- **Modify:** `internal/kernel/broker/labels.go` (`WorkspaceRead Grant = "workspace.read"`, `ErrPanic`, `ErrNoContributor`, `OutcomePanic`)
- **Create:** `internal/kernel/broker/spans.go` (bounded span queue, drop counter, `Close`)
- **Modify:** `internal/kernel/broker/broker_test.go`

## Steps
1. Write the failing tests.
2. Share the checks of `Call` and `CallPlugin` in one function, so they cannot drift.
3. Add `WorkspacePath: WorkspaceRead` to `labelGrants`.
4. Wrap the handler call in a goroutine with `recover`; return on `ctx.Done()`. Document the in-process rules: a handler that ignores `ctx` keeps running until it returns; a handler must not keep or change `req` after it returns; callers pass a copy of mutable values.
5. Replace the direct `onSpan` call with a queue drained by one goroutine.

## Success Criteria
- [ ] Broker tests pass with `-race`; the median latency stays under 1 ms.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/kernel/broker) && grep -q -- '--- PASS: TestCallPluginReachesOnlyNamed' <<<"$out" && grep -q -- '--- PASS: TestHandlerIgnoringDeadline' <<<"$out" && grep -q -- '--- PASS: TestBrokerLatencyBudget' <<<"$out" && make test`

## Risks
- The goroutine per call adds latency → measure it in the existing benchmark. Fall back to a direct call when `ctx` has no deadline.
- An abandoned handler still does its work, such as submitting a job → C2's image `run` checks `ctx` before `Submit`.
