---
phase: 21
title: "move-jobs-panel"
status: pending
priority: P1
effort: "1d"
depends_on: [18, 19, 20]
---

# Phase 21: Move the image-jobs dashboard into the images panel

## Overview
Move the job API (`internal/ui/jobs.go`), the job list and `job.html` into an images panel. Keep the old URLs as aliases. Move `window.RouterOps`, which `operations.js` and `app.js` use, out of `jobs.js` into the kernel before `jobs.js` leaves. Receipt links are sealed with a key the plugin keeps in `Host.State()`, not one derived from the router token.

## Tests (write first)
- [ ] `/job.html#job=…&receipt=…` and `/api/jobs[/…]` still work, served by the images panel; with images disabled they return 404 and the dashboard has no "Image jobs" section.
- [ ] A receipt link opens only its own job and expires after 24 hours; the key persists across restarts in `State()`.
- [ ] `operations.js` and the all-time stats in `app.js` work with `jobs.js` gone (`window.RouterOps` from `router-ops.js`).
- [ ] `ui` no longer imports the images `media` package; `WithExecution` takes no manager.

## Files
- **Create:** `internal/plugins/private/images/panel.go` (panel contribution, job API handler moved from `ui/jobs.go`, `JobLink` with the `State()` key)
- **Move:** `internal/ui/public/{jobs.js,job.html}` → `internal/plugins/private/images/panel/` (`jobs.js` defines `<images-jobs>`)
- **Create:** `internal/ui/public/router-ops.js` (`window.RouterOps`, moved from `jobs.js`; add it to the static allowlist and to `index.html` and `routing.html`)
- **Modify:** `internal/ui/server.go` (drop the job routes and `media`; aliases forward to the panel)
- **Modify:** `internal/ingress/server.go` (`WithExecution` without the manager)
- **Modify:** `internal/ui/dev.go`, `internal/ui/public/index.html`, `internal/ui/public/routing.html` (asset lists and script tags)
- **Delete:** `internal/ui/jobs.go`

## Steps
1. Write the failing tests; move `internal/ui/job_receipt_test.go` with the code.
2. Move `RouterOps` first, in its own commit, and check the dashboard.
3. `run.go` mints job links through the panel instead of a host callback.

## Success Criteria
- [ ] UI, images and Phase 1 tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/ui ./internal/plugins/... ./internal/ingress ./cmd/harness-router && make test`

## Risks
- Links minted before the upgrade stop working because the receipt key changes → they expire within 24 hours; note it in the release notes.
- More than five files change because of the asset move and the script tags → the moves carry no edits beyond the custom-element wrapper. Depends on Phase 20 because both edit `ingress/server.go`.
