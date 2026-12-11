---
phase: 4
title: "add-plugin-voter-seam"
status: completed
priority: P1
effort: "1d"
depends_on: []
---

# Phase 4: Give the router one voter list with kernel-side checks

## Overview
`internal/router/native.go` (rule confirmation) and `internal/router/worktype.go` (work-type scores) each loop over `eligibleVoters`. Put both loops behind one voter list, so a plugin voter can join later without a second code path:
- a `voter` has an ID, a locality and the two questions;
- decision models wrap today's `ConfirmLocalRule` and `ScoreWorkTypes` calls;
- a `PluginVoters` seam (set like `SetAdmitter`) supplies plugin voters; it is empty in this phase.

Move every safety check a verdict needs into one kernel function that runs for any voter, model or plugin: NaN and 0–1 range, the confidence floor, and the `verdictDirective` refusal of a positive `local` verdict for a prompt that tries to dictate routing. `Decide` in `internal/egress/confirm.go` keeps its own checks; export the directive check so the router can apply it too. Export the local-only check for Phase 3.

## Tests (write first)
- [ ] All router, ingress and `cmd` characterization tests pass unchanged: no plugin voters means no behaviour change, including the `left/(len(voters)-i)` budget split.
- [ ] `TestVerdictChecksApplyToEveryVoter`: a fake plugin voter returning NaN, 1.5, a confidence under the floor, or `local` for a prompt with a routing directive is skipped, exactly like a decision model.
- [ ] `TestLocalOnlyExported`: the exported check matches today's `secret` test on work-type metadata.

## Files
- **Create:** `internal/router/plugin_voters.go` (`voter`, `PluginVoters`, `SetPluginVoters`, `acceptVerdict`, `LocalOnly`)
- **Create:** `internal/router/plugin_voters_test.go`
- **Modify:** `internal/router/native.go` (rule loop over the voter list)
- **Modify:** `internal/router/worktype.go` (score loop over the voter list)
- **Modify:** `internal/egress/confirm.go` (export `RoutingDirective`)

## Steps
1. Write the failing tests; run the existing suites first to record the baseline.
2. Refactor the loops without changing order, budget or reasons.
3. Plugin voters are never "local" for `eligibleVoters`' local-only filter unless the plugin is internal.

## Success Criteria
- [ ] Existing tests unchanged; the new tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestVerdictChecksApplyToEveryVoter|TestLocalOnlyExported)$' ./internal/router) && grep -q -- '--- PASS: TestVerdictChecksApplyToEveryVoter' <<<"$out" && grep -q -- '--- PASS: TestLocalOnlyExported' <<<"$out" && make test`

## Risks
- A refactor of the hot loop changes a reason string or the budget → the characterization and acceptance suites run unchanged; any diff blocks the phase.
