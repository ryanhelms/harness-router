---
title: "Plan D1: shadow mode, evaluation sets and staged rollout"
status: pending
goal: "A non-internal voter runs beside the live decision models in shadow mode, is scored by evaluation sets, and goes live for one workspace only after a passing verify; private and local-only turns never reach it."
created: 2026-12-08
mode: default
tdd: true
---

# Plan D1: shadow mode, evaluation sets and staged rollout

## Goal
A non-internal voter runs beside the live decision models in shadow mode, is scored by evaluation sets, and goes live for one workspace only after a passing `plugin verify`. Private and local-only turns never reach a third-party plugin.

## Approach
Entry: Plan C1 shipped (done); C2 may still be in progress, because D1 touches no image code. Design phase 6. First close the broker and loader to third-party private data, so no later phase can open it. Add the `voter.v1` contract for the two questions voters answer today: rule confirmation and work-type scores. The kernel calls plugin voters through `kernel.decision.voter`. Shadow calls run after the live decision, off the hot path, and record both verdicts. Trust records (`rollout.json`, receipts) live under `<home>/plugins/`, outside every plugin directory. Tests use in-process plugins at the third-party tier; Plan D2 swaps in real processes. Plans: D2 `../plan-d2-process-host/plan.md`, D3 `../plan-d3-sandbox-locality/plan.md`, D4 `../plan-d4-language-sdks/plan.md`.

## Success Criteria
- [ ] All existing race and acceptance tests pass unchanged.
- [ ] A third-party plugin never receives the `private` label, whatever its grants or locality (two independent gates).
- [ ] A shadow voter never sees a private turn or a local-only turn, and never changes a decision or its latency budget.
- [ ] `plugin promote` refuses without a passing verify that includes cases the plugin did not write; a live voter acts in its listed workspace only, and only while its identity matches the verified one.
- [ ] One language-neutral label table (`sdk/conformance/v0.1/labels.json`) drives the kernel broker and every testkit.

## Definition of Done
- test_suite_passes: make -C ~/GitHub/ryanhelms/harness-router test
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestThirdPartyNeverPrivate' ./internal/kernel/broker ./internal/kernel/loader) && grep -q -- '--- PASS: TestThirdPartyNeverPrivateBroker' <<<"$out" && grep -q -- '--- PASS: TestThirdPartyNeverPrivateLoader' <<<"$out"
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestShadow' ./internal/router) && grep -q -- '--- PASS: TestShadowSkipsPrivateAndLocalOnly' <<<"$out" && grep -q -- '--- PASS: TestShadowNeverChangesDecision' <<<"$out"
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestLiveVoter' ./cmd/harness-router) && grep -q -- '--- PASS: TestLiveVoterOneWorkspaceOnly' <<<"$out"
- cmd_exits_zero: cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go run -mod=readonly ./sdk/tools/codegen -schema sdk/schema -conformance sdk/conformance -out sdk/go -check

## Test Seams
Every command runs in `~/GitHub/ryanhelms/harness-router` with `GOWORK=off` and `-mod=readonly`. Every Verify names its new tests, greps for `--- PASS`, and ends with `make test`.
- `go test ./internal/router -run Shadow` - fake voters record every envelope they receive - none
- `go test ./cmd/harness-router -run 'Verify|Live'` - temp `HARNESS_ROUTER_HOME`, in-process third-party test plugin - none

## Out of Scope
- Process plugins, install and pins (D2); sandbox verification (D3); TypeScript and Python (D4).
- Shadow mode for matchers and configuration layers: their slots have no consumer until Plan E. Moving the `systemone` client itself into the voter slot: Plan E.
- Third-party generators: a generator's output reaches the user, so shadow mode cannot protect it. Plan E, after D proves the host with voters.

## Dependencies needing approval
None. D1 uses the standard library and modules already in `go.mod`.

## Phases

| # | Phase | Status | Depends on | Effort |
|---|---|---|---|---|
| 1 | [close-private-to-third-party](phase-01-close-private-to-third-party.md) | pending | - | 4h |
| 2 | [add-voter-contract](phase-02-add-voter-contract.md) | pending | - | 1d |
| 3 | [add-voter-host-adapter](phase-03-add-voter-host-adapter.md) | pending | 1, 2 | 4h |
| 4 | [add-plugin-voter-seam](phase-04-add-plugin-voter-seam.md) | pending | - | 1d |
| 5 | [add-shadow-runner](phase-05-add-shadow-runner.md) | pending | 3, 4 | 1d |
| 6 | [record-shadow-votes](phase-06-record-shadow-votes.md) | pending | 5 | 4h |
| 7 | [add-stats-shadow](phase-07-add-stats-shadow.md) | pending | 6 | 4h |
| 8 | [add-evaluation-sets](phase-08-add-evaluation-sets.md) | pending | 3, 4 | 1d |
| 9 | [add-plugin-verify](phase-09-add-plugin-verify.md) | pending | 7, 8 | 1d |
| 10 | [add-staged-rollout](phase-10-add-staged-rollout.md) | pending | 5, 9 | 1d |
| 11 | [reload-rollout-and-doctor](phase-11-reload-rollout-and-doctor.md) | pending | 10 | 4h |
| 12 | [add-label-table](phase-12-add-label-table.md) | pending | 1 | 4h |
| 13 | [delegate-label-checks](phase-13-delegate-label-checks.md) | pending | 12 | 4h |

Parallel waves (no shared files within a wave): {1, 2, 4} → {3, 12} → {5, 8, 13} → {6} → {7} → {9} → {10} → {11}. Phase 12 feeds D4's testkits.

## Constraints
- No routing change unless a plugin voter is installed and promoted. `GOWORK=off`, `-mod=readonly`, `CGO_ENABLED=0`, Go 1.27.3; no new dependencies.
- Kernel checks stay in kernel code: a plugin verdict gets the same range, NaN, confidence-floor and `verdictDirective` checks as a decision model's.

## Risks
- Shadow calls add load and cost on ordinary turns → a bounded queue that drops when full and counts the drops; never blocks the turn.
- `voter.v1` becomes permanent at the next `sdk/go` tag → it lands before C2 Phase 15's tag, or the tag waits (see `../decisions.md`).

## References
- Design: `design/plugin-architecture.md` (Enhancements; build order phase 6) · `../roadmap.md`, `../decisions.md`
