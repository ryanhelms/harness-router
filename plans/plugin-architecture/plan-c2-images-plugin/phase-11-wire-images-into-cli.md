---
phase: 11
title: "wire-images-into-cli"
status: completed
priority: P1
effort: "4h"
depends_on: [10]
---

# Phase 11: Wire images into the CLI and make it optional at build time

## Overview
CLI commands load config in their own process, without the daemon's loader. Make every one of them see the same catalog. `plugins_images.go`'s `init()` registers the linked descriptors, and `config.init()` stops registering ming and flux3. Kernel tests already use the Phase 5 fixtures. Add the `no_images` stub, so the router builds and runs without the plugin. `config try` uses the router admitters instead of `media.New`.

## Tests (write first)
- [ ] `TestEnableImagesDisabled`: `enable-images` works as today, refuses with a clear message when `plugins.disabled` lists images, and says the build has no images under `-tags no_images`.
- [ ] `TestConfigTryNoMedia`: `config try` routes an image prompt through the admitter and creates no `media.Manager`.
- [ ] All kernel packages pass with `config.init()` registering nothing.
- [ ] `go build -tags no_images ./cmd/harness-router` compiles, and `go list -tags no_images -deps` of it has no `internal/plugins`.

## Files
- **Modify:** `cmd/harness-router/plugins_images.go` (`init()` registers descriptors)
- **Create:** `cmd/harness-router/images_disabled.go` (`//go:build no_images`; stubs for `enable-images` and the loader entry)
- **Modify:** `cmd/harness-router/images.go` (`//go:build !no_images`; call into the plugin; also tag `images_test.go` and `images_live_test.go`)
- **Modify:** `cmd/harness-router/config_command.go` (drop `media.New`)
- **Modify:** `internal/config/worktype.go` (drop the image registrations from `init()`)

## Steps
1. Write the failing tests.
2. Check that `main.go` needs no change: the loader entry comes from `plugins_images.go` or the stub. If it does, list it here.

## Success Criteria
- [ ] All tests pass, with and without `-tags no_images` for `./cmd/harness-router`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./cmd/harness-router) && grep -q -- '--- PASS: TestEnableImagesDisabled' <<<"$out" && grep -q -- '--- PASS: TestConfigTryNoMedia' <<<"$out" && GOWORK=off go test -mod=readonly -count=1 -tags no_images ./cmd/harness-router && deps=$(GOWORK=off go list -mod=readonly -tags no_images -deps ./cmd/harness-router) && ! grep -q internal/plugins <<<"$deps" && make test`

## Risks
- `internal/adapters/command.go` builds its own `config.Store` → it sees Unavailable image models, which is safe; nothing there depends on image capability.
