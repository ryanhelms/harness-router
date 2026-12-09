---
phase: 1
title: "pin-image-behaviour"
status: completed
priority: P1
effort: "1d"
depends_on: []
---

# Phase 1: Pin today's image behaviour

## Overview
Write characterization tests in `cmd/harness-router`, the composition root. Only `cmd` may import the images plugin once it exists. Split the tests into frozen assertion files and one fixture file. The fixture builds the server and registers a fake worker; later phases may edit only the fixture (Phases 6, 10, 13). The assertion files must pass on today's code and stay unchanged.

**Private-turn result (today):** with a local voter, a private image turn queues the job (`action: local`, `job_id`, `job_url`; the voter gets `/api/show` then `/v1/systemone`; the trace keeps top-level `job_id`); with only a remote voter, it blocks with text `Work type decision unavailable` (trace: 403, `privacy_blocked`, tier `private`), queues nothing and sends nothing to the voter.

**Operations route:** there is no `/v1/operations` today; the jobs tests use `POST /_router/operate`, the route the CLI and MCP tools call.

## Tests (write first, must pass on today's code)
- [x] `TestCharacterizationImageJob`: an enabled `image-generation` work type with a ready fake worker. An image prompt returns `NativeResult{Action: local, JobID, JobURL}` and records an event with `job_id`, `work_type` and `selected_model`.
- [x] `TestCharacterizationPrivateImageLocalVoter`: a private turn with a **local** System One voter. Record whether the job queues.
- [x] `TestCharacterizationPrivateImageRemoteVoter`: the same with only a remote voter. `eligibleVoters` drops it, so the turn falls back. This pins the voter gate, not image privacy.
- [x] Image size: a prompt naming 2048 px picks a worker that supports it; an unsupported size drops the candidate; no size picks 1024.
- [x] Preview with no availability hook: `worker_readiness` is `unknown` and the reason says readiness is pending; `/_router/test-route` output keeps `image_size` and `worker_readiness`.
- [x] A coding prompt with an image work type enabled never reaches the voter.
- [x] `TestCharacterizationGatewayRefusal`: a gateway (`/v1/*`) request with a local image decision gets 409 with today's text.
- [x] `jobs list|get|cancel|retry` over `/v1/operations` returns today's status codes (404, 409, 429, 503); `stats traces` shows top-level `job_id`.
- [x] Receipt links: a fresh `job.html` link opens its one job with no dashboard session; a receipt cannot cancel or retry; a link minted with today's key still opens after the code changes.
- [x] A config with `mlx/ming` and `mlx/flux3-klein` loads; `enable-images --model flux3` keeps the operator's examples and enabled state; `/api/work-types` includes `image_worker.square_sizes`.

## Files
- **Create:** `cmd/harness-router/images_fixture_test.go` (`//go:build !no_images`; server construction, fake worker with its own ID `test/fake-image` and protocol `fakeimg`; the only file later phases may edit)
- **Create:** `cmd/harness-router/images_characterization_test.go` (`//go:build !no_images`; routing, jobs, receipts, gateway)
- **Create:** `cmd/harness-router/images_cli_characterization_test.go` (`//go:build !no_images`; `enable-images`, `rules_config` preview, config loading, work-type summary)

## Steps
1. Write the fixture: register the fake through `media.RegisterWorker`, which refuses the ming and flux3 IDs, so the fake needs its own ID.
2. Assert observable outputs only: HTTP bodies, status codes, recorded events, `config.yaml` bytes.
3. Write the private-turn results into this file's Overview as one line. C2 Phase 10 sets the images grants from the local-voter case.

## Success Criteria
- [x] All three files pass on today's `develop` with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run 'Characterization' ./cmd/harness-router) && grep -q -- '--- PASS: TestCharacterizationImageJob' <<<"$out" && grep -q -- '--- PASS: TestCharacterizationPrivateImageLocalVoter' <<<"$out" && grep -q -- '--- PASS: TestCharacterizationGatewayRefusal' <<<"$out" && make test`

## Risks
- A later phase edits an assertion file to make it pass → review rule: only the fixture changes; any assertion change names a compatibility decision in `decisions.md`.
