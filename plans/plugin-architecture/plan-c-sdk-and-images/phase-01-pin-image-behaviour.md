---
phase: 1
title: "pin-image-behaviour"
status: pending
priority: P1
effort: "4h"
depends_on: []
---

# Phase 1: Pin today's image behaviour

## Overview
Write characterization tests in `cmd/harness-router`, the composition root, where they survive the extraction: after Phase 18 only `cmd` may import the images plugin. They must pass on today's code. Phases 8–21 may not change them, except where a phase names a compatibility alias.

## Tests (write first, must pass on today's code)
- [ ] An enabled `image-generation` work type with a ready worker: an image prompt returns `NativeResult{Action: local, JobID, JobURL}` and records an event with `job_id`, `work_type` and `selected_model`.
- [ ] A **private** turn with the same setup: record what happens today (the code suggests it queues a local job, because `localOnly` only skips remote voting). Phase 5 sets the images grants from this result.
- [ ] Image size: a prompt naming 2048 px picks a worker that supports it; an unsupported size drops the candidate; no size picks 1024.
- [ ] Preview with no availability hook: `worker_readiness` is `unknown` and the reason says readiness is pending.
- [ ] A coding prompt with an image work type enabled never reaches the voter (`imageMeta`, `asksImage`).
- [ ] `jobs list|get|cancel|retry` over `/v1/operations` returns today's status codes (404, 409, 429, 503).
- [ ] `/api/jobs` and `job.html` receipt links: a fresh link opens the one job; a link for another workspace does not.
- [ ] A config that holds `mlx/ming` and `mlx/flux3-klein` loads, and `enable-images --model flux3` keeps the operator's examples and enabled state.

## Files
- **Create:** `cmd/harness-router/images_characterization_test.go` (`//go:build !no_images`; builds the server with `ingress.New` and drives `/v1/native`, `/v1/operations`, `/api/jobs`)
- **Create:** `cmd/harness-router/images_cli_characterization_test.go` (`//go:build !no_images`; `enable-images`, `rules_config` preview, config loading)

## Steps
1. Reuse the fakes in `cmd/harness-router/images_test.go`. Register a fake worker with the exported `media.RegisterWorker`, so no real worker runs. (`internal/media/export_test.go` helpers are visible only to `media`'s own tests.)
2. Assert observable outputs only (HTTP bodies, status codes, recorded events, `config.yaml` bytes), never internal types that later phases move.
3. Write the private-turn result into this file's Overview as a one-line note.

## Success Criteria
- [ ] Both files pass on today's `develop` with `-race`.
- [ ] Phase 18 also tags `cmd/harness-router/images_test.go` and `images_live_test.go` `!no_images`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race -run 'Characterization' ./cmd/harness-router && make test`

## Risks
- Tests couple to `media` internals and break when Phase 14 moves it → only the fake-worker registration touches `media`; Phase 14 updates that import.
