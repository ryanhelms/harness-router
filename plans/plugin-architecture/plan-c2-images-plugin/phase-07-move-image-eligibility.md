---
phase: 7
title: "move-image-eligibility"
status: completed
priority: P1
effort: "1d"
depends_on: [6]  # also C1 Phase 11 (kernel host conversions)
---

# Phase 7: Move image eligibility behind an admission hook

## Overview
Remove the image branches from the router and the voter prompt. The router gets one hook per non-text capability:
- `Admit(prompt facts, work type, candidates) → kept candidates, readiness, extension`
- a voter hint `{yes, no}`

A capability with no admitter is ineligible, which covers the disabled case. The image logic moves into the images package: `imageMeta`, `asksImage`, `imageRequestSize`, size support and the 1024 default. It works on `generatev1` types only. `internal/kernel/host` converts `config.WorkType` and `ir.Request` (the C1 Phase 11 converters). This phase wires the hook directly from `cmd`; Phase 10 puts it behind `kernel.generate`.

## Tests (write first)
- [ ] `TestNoAdmitterIneligible` (router): a non-text work type with no admitter is ineligible, and turns route as if it were absent.
- [ ] `TestImagesAdmit` (images): Phase 1's size, preview and voter-gating cases, at the package level.
- [ ] `TestVoterPromptUnchanged` (egress): the voter prompt for an image work type is byte-identical to today.
- [ ] Phase 1 tests pass unchanged.

## Files
- **Modify:** `internal/router/worktype.go` (call `Engine.Admitters[capability]`; drop the image branches; fold `Engine.Available` into `Admit`)
- **Modify:** `internal/router/router.go` (`Admitter` interface, `Engine.Admitters`; drop the Phase 3 helpers)
- **Modify:** `internal/egress/worktype.go` (voter hint from the admitter)
- **Create:** `internal/plugins/private/images/admit.go` (moved logic and the `images` extension helpers, on SDK types)
- **Create:** `internal/plugins/private/images/admit_test.go`
- **Modify:** `cmd/harness-router/plugins.go` (set `engine.Admitters` and the egress hint through a host adapter)

## Steps
1. Write the failing tests.
2. Move the code; change only names and types.

## Success Criteria
- [ ] Router, egress, images and Phase 1 tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/router ./internal/egress ./internal/plugins/private/images) && grep -q -- '--- PASS: TestNoAdmitterIneligible' <<<"$out" && grep -q -- '--- PASS: TestImagesAdmit' <<<"$out" && grep -q -- '--- PASS: TestVoterPromptUnchanged' <<<"$out" && make test`

## Risks
- Six files → `plugins.go` is a two-line wiring change.
