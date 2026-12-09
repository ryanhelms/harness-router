---
phase: 5
title: "verify-images-locality"
status: pending
priority: P1
effort: "1d"
depends_on: [2, 4]
---

# Phase 5: Replace images' trust-by-assertion with verification

## Overview
The decision "Images is trusted with private turns by assertion" in `../decisions.md` grants images `prompt.private` and `LocalVerified` because its workers run under `sandbox-exec`. After Phase 4 the workers start only through the kernel launcher. Now:
- At load, `cmd` verifies the worker spec template (profile digest, limits) with `sandbox.Verify` and puts the result in the images entry's `Sandbox` field. Images is `LocalVerified` only if it passes.
- Remove the loader's temporary `assertedLocal: images` exception (Phase 2).

If verification fails (Linux, or a broken `sandbox-exec`), images loads as `network`. The broker then refuses private image calls, and a private image turn blocks the way the remote-only voter case blocks today. Ordinary image turns are unchanged.

The C2 characterization files (created in `e52e643`, C2 Phase 1) stay frozen. Only `images_fixture_test.go` changes: it passes `sandboxtest.Verified(t)` (Phase 3) for its fake workers, so the pinned private-turn result still holds on Linux CI.

## Tests (write first)
- [ ] The C2 Phase 1 characterization tests pass with only the fixture changed.
- [ ] `TestImagesPrivateNeedsVerifiedWorker`: with a failed verification, a private image turn blocks (403, `privacy_blocked`) and queues nothing; an ordinary image turn still queues.
- [ ] `TestNoAssertedLocality`: the loader has no exception left; a private entry that sets `LocalVerified` without a verification is refused.

## Files
- **Modify:** `cmd/harness-router/plugins_images.go` (verify, set `Sandbox`)
- **Modify:** `internal/kernel/loader/loader.go` (drop `assertedLocal`)
- **Modify:** `internal/kernel/loader/loader_test.go`
- **Modify:** `cmd/harness-router/images_fixture_test.go`
- **Create:** `cmd/harness-router/images_sandbox_test.go`

## Steps
1. Write the failing tests.
2. Mark the assertion decision superseded in `../decisions.md`, with the date of this phase.

## Success Criteria
- [ ] Images, loader and `cmd` tests pass on Linux and macOS.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && git diff --quiet e52e643 -- cmd/harness-router/images_characterization_test.go cmd/harness-router/images_cli_characterization_test.go && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestImagesPrivateNeedsVerifiedWorker|TestCharacterizationPrivateImageLocalVoter)$' ./cmd/harness-router) && grep -q -- '--- PASS: TestImagesPrivateNeedsVerifiedWorker' <<<"$out" && grep -q -- '--- PASS: TestCharacterizationPrivateImageLocalVoter' <<<"$out" && make test`

## Risks
- Users whose `sandbox-exec` fails the probe lose private image turns → the release note says so, and `doctor` names the failed probe step.
- The in-process images code is still trusted as linked first-party code → Phase 3's boundary test limits it to spawning and dialing through the kernel.
