---
phase: 18
title: "register-images-plugin"
status: pending
priority: P1
effort: "1d"
depends_on: [10, 16, 17]
---

# Phase 18: Register `images` as a private plugin

## Overview
`images` becomes an SDK plugin loaded by the kernel host:
- It declares `images.worker` (Extend, minimum tier third-party, label `prompt`).
- It contributes ming and flux3 to `images.worker`.
- It contributes an image generator to `kernel.generate`. `describe` fills the config catalog; `admit` is the Phase 17 logic; `run` is today's `queueImage`, calling `images.worker` through its own broker client.

The kernel never calls `images.worker`. It links in behind the build tag `!no_images`.

## Tests (write first)
- [ ] Phase 1 tests pass with `images` loaded through the host.
- [ ] `run` on a private turn reaches a worker only if that worker holds `prompt.private` and `LocalVerified`: a third-party `images.worker` contributor gets `ErrLabelDenied`.
- [ ] The kernel calling `images.worker` returns `ErrCaller`.
- [ ] `enable-images` works as today and refuses with a clear message when images is disabled or not built.
- [ ] `go build -tags no_images ./cmd/harness-router` compiles.

## Files
- **Create:** `internal/plugins/private/images/plugin.go` (`Manifest`, `Register`)
- **Create:** `internal/plugins/private/images/run.go` (`queueImage` moved from ingress; returns a `generate.v1` run reply)
- **Modify:** `internal/ingress/native.go` (drop the kernel's image executor; map a generate reply to `NativeResult`)
- **Modify:** `internal/ingress/server.go` (`New` no longer calls `media.New`; `cmd` passes the plugin's manager)
- **Modify:** `cmd/harness-router/plugins_images.go` (adds the images loader entry with its grants and legacy `Dir`)
- **Modify:** `cmd/harness-router/images.go` (`//go:build !no_images`; call into the plugin; a `no_images` stub says the build has no images; tag `images_test.go` and `images_live_test.go` the same way)

Six source files: removing the kernel's image executor and adding the plugin's must land together, or two `image.generate` generators fail at load.

## Steps
1. Write the failing tests.
2. The plugin owns the only `media.Manager`, so the GPU lease lock has one holder. Until Phases 20–21, `cmd` hands that manager to `ingress.Server.Media` and `ui.WithExecution`. `config_command.go` `try` uses the router admitters instead of `media.New`.
3. The catalog stays filled from linked plugins (Phase 14). At load, the loader checks that each enabled generator's `describe` matches its catalog entries and fails startup if not. `enable-images` refuses when `plugins.disabled` lists images.
4. The job link is still minted by `ui.JobLink` through a host callback until Phase 21.

## Success Criteria
- [ ] All tests pass; `./cmd/harness-router` also passes with `-tags no_images`. Only `cmd` files carry the tag, so tagging kernel packages would test nothing.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/plugins/... ./internal/ingress ./cmd/harness-router && GOWORK=off go test -mod=readonly -tags no_images ./cmd/harness-router && make test`

## Risks
- Two managers on one `media` directory would fight over the GPU lease → the test asserts that `New` runs once per daemon.
