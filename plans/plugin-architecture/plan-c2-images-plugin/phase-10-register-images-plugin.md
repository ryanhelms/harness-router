---
phase: 10
title: "register-images-plugin"
status: completed
priority: P1
effort: "1d"
depends_on: [8]  # also C1 Phases 7 and 11
---

# Phase 10: Register `images` as a private plugin

## Overview
`images` becomes an SDK plugin loaded by the kernel host:
- It declares `images.worker` (Extend, minimum tier third-party, label `prompt`), and contributes ming and flux3 to it.
- It contributes an image generator to `kernel.generate`:
  - `describe` gives its models, voter hint and `gateway_refusal` (today's 409 text);
  - `admit` is the Phase 7 logic;
  - `run` is today's `queueImage`, which checks `ctx` before `Submit` and calls `images.worker` through its own broker client.

The kernel never calls `images.worker`. The loader entry sets grants from Phase 1's local-voter result: if private image jobs queue today, images gets `prompt.read`, `prompt.private`, `workspace.read` and `LocalVerified`.

## Tests (write first)
- [ ] Phase 1 tests pass with images loaded through the host; only the fixture changes.
- [ ] `TestThirdPartyWorkerDeniedPrivate`: on a private turn, `run` reaches a worker only if it holds `prompt.private` and `LocalVerified`; a third-party `images.worker` contributor gets `ErrLabelDenied`.
- [ ] `TestKernelCannotCallWorker`: the kernel calling `images.worker` returns `ErrCaller`.
- [ ] `TestRunHonoursDeadline`: `run` with an expired `ctx` submits no job.
- [ ] The gateway still answers 409 with the generator's `gateway_refusal`.
- [ ] `TestNativeSubmission` (moved from `media/native_submission_test.go` to `cmd/harness-router`) passes.

## Files
- **Create:** `internal/plugins/private/images/plugin.go` (`Manifest`, `Register`)
- **Create:** `internal/plugins/private/images/run.go` (`queueImage` moved from ingress, returning a `generate.v1` run reply)
- **Modify:** `internal/ingress/native.go` (drop the kernel's image executor; map a generate reply to `NativeResult`; gateway refusal from `describe`)
- **Modify:** `internal/ingress/server.go` (`New` no longer calls `media.New`; `cmd` passes the plugin's manager until Phases 12–13)
- **Create:** `cmd/harness-router/plugins_images.go` (`//go:build !no_images`; loader entry with grants and the legacy `Dir` `<home>/media`)
- **Move:** `internal/plugins/private/images/media/native_submission_test.go` → `cmd/harness-router/native_submission_test.go` (`//go:build !no_images`)

## Steps
1. Write the failing tests.
2. The plugin owns the only `media.Manager`, so the GPU lease lock has one holder.
3. At load, the loader checks that each enabled generator's `describe` matches its catalog entries; startup fails if not.
4. Remove the Phase 8 allowlist entry for `native_submission_test.go`.

## Success Criteria
- [ ] Images, ingress, CLI and Phase 1 tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/plugins/private/images ./cmd/harness-router) && grep -q -- '--- PASS: TestThirdPartyWorkerDeniedPrivate' <<<"$out" && grep -q -- '--- PASS: TestKernelCannotCallWorker' <<<"$out" && grep -q -- '--- PASS: TestRunHonoursDeadline' <<<"$out" && make test`

## Risks
- Six files plus a move → removing the kernel's image executor and adding the plugin's must land together, or two `image.generate` generators fail at load.
- Two managers on one `media` directory would fight over the GPU lease → a test asserts that `media.New` runs once per daemon.
