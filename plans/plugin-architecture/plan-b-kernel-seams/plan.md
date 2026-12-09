---
title: "Open the Harness Router kernel seams"
status: completed
goal: "The kernel has namespaced decision extensions, a capability registry, a Backend/Tx configuration store and a slot registry with a broker, with no change in routing behaviour."
created: 2026-12-08
mode: default
tdd: true
---

# Open the Harness Router kernel seams

## Goal
The kernel has namespaced decision extensions, a capability registry, a `Backend`/`Tx` configuration store and a slot registry with a broker, with no change in routing behaviour.

## Approach
Refactor in place, tests first (mandatory for refactors). Add `Extensions` to `router.Decision` and `telemetry.Event`, sanitized at record time and stored in the existing `metadata` JSON column. Replace the image capability checks in ingress with a registry where an empty capability means text. Move every `config.yaml` read and write behind `config.Backend` and `config.Tx`: first the backend and its contract, then `Store` and the setup transaction, then the editors, then reload, watch and the dashboard bootstrap. Add `internal/kernel/slots` and `internal/kernel/broker` with a measured latency budget; Plan C wires built-ins into them. Paths are relative to the router repository root (after Plan A). Design: `design/plugin-architecture.md`.

## Success Criteria
- [ ] All existing race and acceptance tests pass unchanged.
- [ ] Old telemetry rows load; new rows round-trip valid extensions; invalid ones are dropped with a reason and never drop other events.
- [ ] No production code outside `internal/config/backend*.go` reads or writes `config.yaml`.
- [ ] Setup, editors and the daemon watcher behave as today: same lock, same conflict checks, same write order and rollback, no rewrite on unchanged saves.
- [ ] Registry and broker enforce tier, order, labels, grants, deadline and depth; broker overhead under 1 ms per in-process call.

## Definition of Done
- test_suite_passes: make -C ~/GitHub/ryanhelms/harness-router test
- shell: cd ~/GitHub/ryanhelms/harness-router && test -z "$(grep -rln 'config.yaml' --include='*.go' internal cmd | grep -v _test | grep -v 'internal/config/backend')"
- cmd_exits_zero: cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -run TestBrokerLatencyBudget -count=1 ./internal/kernel/broker

## Test Seams
Every command runs in the router clone `~/GitHub/ryanhelms/harness-router` (created by Plan A). Every phase's Verify ends with `make test`, as `decisions.md` requires.
- `go test ./internal/telemetry ./internal/router ./internal/ingress` - fails on missing `Extensions` until Phase 1 - none
- `go test ./internal/kernel/capability ./internal/ingress` - fails to compile until Phase 2 - none
- `go test ./internal/config/...` - backend contract fails until Phase 3; characterization tests guard Phases 4–6 - temp `HARNESS_ROUTER_HOME`
- `go test ./internal/kernel/slots ./internal/kernel/broker` - fails to compile until Phases 7–8 - none

## Out of Scope
- Registering built-ins as slots; SDK data types; moving `JobID`, `Native`, `ImageSize`, `WorkerReadiness` into `Extensions` - Plan C.
- Bootstrap file, layers, remote backends, last-known-good cache, reordering setup to policy-then-receipt - Plan E.
- Sandbox-verified locality and contract schemas - Plans C and D; Plan B uses stubs.

## Phases

| # | Phase | Status | Depends on | Effort |
|---|---|---|---|---|
| 1 | [add-decision-extensions](phase-01-add-decision-extensions.md) | completed | - | 4h |
| 2 | [add-capability-registry](phase-02-add-capability-registry.md) | completed | 1 | 4h |
| 3 | [define-config-backend](phase-03-define-config-backend.md) | completed | - | 1d |
| 4 | [wire-store-and-setup-to-backend](phase-04-wire-store-and-setup-to-backend.md) | completed | 3 | 1d |
| 5 | [route-config-editors-through-tx](phase-05-route-config-editors-through-tx.md) | completed | 4 | 1d |
| 6 | [route-reload-and-watch-through-backend](phase-06-route-reload-and-watch-through-backend.md) | completed | 5 | 4h |
| 7 | [add-slot-registry](phase-07-add-slot-registry.md) | completed | - | 1d |
| 8 | [add-broker](phase-08-add-broker.md) | completed | 7 | 1d |

Eight phases, one over the usual seven: the configuration refactor needs four ordered steps to stay within five files each. Parallel groups: {1, 3, 7} → {2, 4, 8} → 5 → 6.

## Constraints
- No routing behaviour change; existing tests define unchanged.
- `GOWORK=off`, `-mod=readonly`; no new dependencies without asking.
- Setup keeps today's sequence (`setup.go` `publish`): take `decision-setup.lock`; if the policy bytes are unchanged, write only the receipt; otherwise write a bridge receipt carrying `PriorFingerprint`, commit the policy, then compact the receipt; on failure restore the prior receipt, or remove it if there was none. `CompleteSetup` removes a matching receipt before verifying. `PrepareDashboard` also writes `config.yaml`.

## Risks
- Phase 5 touches five editors with subtle checks → one file per commit; config, ui and ingress tests after each.
- Broker overhead on the hot path → the latency test is a DoD gate.
- Fresh-install handling → not-found errors keep satisfying `os.IsNotExist`.

## Audit
- `reports/audit-261208-1145-plan-b-kernel-seams.md` (revise-before-cook; all findings applied 2026-12-08)

## References
- Design: `design/plugin-architecture.md` · Roadmap and decisions: `../roadmap.md`, `../decisions.md`
