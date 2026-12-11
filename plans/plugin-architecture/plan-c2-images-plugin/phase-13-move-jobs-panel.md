---
phase: 13
title: "move-jobs-panel"
status: completed
priority: P1
effort: "1d"
depends_on: [9, 12]
---

# Phase 13: Move the image-jobs dashboard into the images panel

## Overview
Move the job API (`internal/ui/jobs.go`), the job list and `job.html` into an images panel with `receipt_read`. Keep the old URLs as kernel aliases into the panel. Move `window.RouterOps`, which `operations.js` and `app.js` use, out of `jobs.js` into the kernel before `jobs.js` leaves. The panel handler uses only SDK types and the scope the panel host passes; it uses no `ui` helpers.

## Tests (write first)
- [ ] `TestJobAliases`: `/job.html#job=…&receipt=…` and `/api/jobs[/…]` work through the images panel, including a link minted before the change. With images disabled they return 404, and the dashboard has no "Image jobs" section.
- [ ] `TestRouterOpsWithoutJobs`: `operations.js` and the all-time stats in `app.js` work with `jobs.js` gone (`window.RouterOps` from `router-ops.js`).
- [ ] `ui` no longer imports the images `media` package; `WithExecution` takes no manager.
- [ ] Phase 1 receipt and job tests pass with only the fixture changed.

## Files
- **Create:** `internal/plugins/private/images/panel.go` (panel contribution; job API handler moved from `ui/jobs.go`; links minted through `Host.MintReceipt`)
- **Move:** `internal/ui/public/{jobs.js,job.html}` → `internal/plugins/private/images/panel/` (`jobs.js` defines `<images-jobs>`)
- **Create:** `internal/ui/public/router-ops.js` (`window.RouterOps`, moved from `jobs.js`)
- **Modify:** `internal/ui/server.go` (drop the job routes and `media`; aliases; static allowlist)
- **Modify:** `internal/ingress/server.go` (`WithExecution` without the manager)
- **Modify:** `internal/ui/dev.go`, `internal/ui/public/index.html`, `internal/ui/public/routing.html` (asset lists and script tags)
- **Move:** `internal/ui/job_receipt_test.go` → `internal/plugins/private/images/panel_test.go`
- **Delete:** `internal/ui/jobs.go`

## Steps
1. Write the failing tests.
2. Move `RouterOps` first, in its own commit, and check the dashboard.
3. `run.go` mints job links through the panel.

## Success Criteria
- [ ] UI, images and Phase 1 tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/ui ./internal/plugins/private/images ./cmd/harness-router) && grep -q -- '--- PASS: TestJobAliases' <<<"$out" && grep -q -- '--- PASS: TestRouterOpsWithoutJobs' <<<"$out" && make test`

## Risks
- More than five files change because of the asset moves and script tags → the moves carry no edits beyond the custom-element wrapper.
