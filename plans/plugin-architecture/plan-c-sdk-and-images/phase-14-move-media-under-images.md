---
phase: 14
title: "move-media-under-images"
status: pending
priority: P1
effort: "1d"
depends_on: [8, 12]
---

# Phase 14: Move `internal/media` under the images plugin

## Overview
`git mv internal/media internal/plugins/private/images/media` and cut its imports of `internal/config`. This is mechanical, but it touches more than five files: every `media` file plus the files that import it. Keep this commit free of behaviour changes. No other phase in its wave edits a file that imports `media`.

## Tests (write first)
- [ ] The moved package's tests pass unchanged except import paths.
- [ ] `go list -deps ./internal/plugins/private/images/media` contains no `internal/config`.
- [ ] Phase 1 tests pass unchanged.

## Files
- **Move:** `internal/media/*` → `internal/plugins/private/images/media/` (git mv, history kept)
- **Create:** `internal/plugins/private/images/media/models.go` (`MingModelID`, `Flux3ModelID`, wire models and descriptors; `WorkerCapability` replaces `config.ImageWorkerCapability`; a local atomic write replaces `config.Atomic`)
- **Modify (imports only):** `internal/ingress/{server,native,observation,operations}.go`, `internal/ui/{server,jobs}.go`, `cmd/harness-router/{images,config_command}.go`
- **Modify:** `internal/config/worktype.go` (drop the image registrations from `init()`)
- **Create:** `cmd/harness-router/plugins_images.go` (`//go:build !no_images`; its `init()` passes `media`'s descriptors to `config.RegisterGeneratorModel`, so every CLI command and the daemon see the same catalog)

## Steps
1. `git mv` in one commit with only import fixes.
2. In a second commit, add `models.go` and remove the `config` imports from `media`. `media` still imports the root `bundle` package for the worker scripts; Phase 22 allowlists that.
3. Leave the config constants as aliases for one phase, so `router/worktype.go` compiles until Phase 17.

## Success Criteria
- [ ] `internal/media` no longer exists; all tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && test ! -d internal/media && GOWORK=off go test -mod=readonly -race ./internal/plugins/... ./internal/ingress ./internal/ui ./cmd/harness-router && make test`

## Risks
- `config` must never import a plugin → `cmd` registers the descriptors. The catalog holds models of *linked* plugins; whether a plugin is enabled gates only its admitter and executor (Phases 17–18), so a disabled plugin's models stay valid and ineligible.
