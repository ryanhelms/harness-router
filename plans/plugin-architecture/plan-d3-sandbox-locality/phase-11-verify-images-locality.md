---
phase: 11
title: "verify-images-locality"
status: pending
priority: P1
effort: "1d"
depends_on: [6, 10]
---

# Phase 11: Make images' locality come from verification (needs sign-off)

**Ask first.** Before this phase starts, the user must settle the open decision "What macOS `local-verified` means" in `../decisions.md`. If the user does not accept the probe from Phase 5 as enough, this phase stops: images keeps its assertion, and the decision records the caveat.

## Overview
The decision "Images is trusted with private turns by assertion" grants images `prompt.private` and `LocalVerified` because its workers run under `sandbox-exec`. After Phase 9 the workers start only through the kernel launcher. Now:
- `cmd` verifies each worker's composed spec with `sandbox.Verify` lazily, on that worker's first use, and caches the result by profile digest. A worker installed after the daemon starts is verified on its first job.
- Images is `LocalVerified` for a job only if that job's worker passed. Otherwise the broker refuses the private label, and a private image turn blocks (403 `privacy_blocked`), as the remote-only voter case blocks today. Ordinary image turns are unchanged.
- Remove the loader's temporary `assertedLocal: images` exception (Phase 6).

The C2 characterization files (created in `e52e643`, C2 Phase 1) stay frozen. Only `images_fixture_test.go` changes: it passes `sandboxtest.Verified` (Phase 7) for its fake workers.

## Tests (write first)
- [ ] The C2 Phase 1 characterization tests pass with only the fixture changed.
- [ ] `TestImagesPrivateNeedsVerifiedWorker`: with a failed verification, a private image turn returns 403 `privacy_blocked` and queues nothing; an ordinary image turn still queues.
- [ ] `TestImagesVerifyLazilyPerWorker`: a second worker is verified on its first job, once.
- [ ] `TestNoAssertedLocality`: the loader has no exception left.

## Files
- **Modify:** `cmd/harness-router/plugins_images.go` (lazy verify per digest)
- **Modify:** `internal/kernel/loader/loader.go` (drop `assertedLocal`)
- **Modify:** `internal/ingress/native.go` (map the broker's `ErrLabelDenied` on a private image call to 403 `privacy_blocked`)
- **Modify:** `cmd/harness-router/images_fixture_test.go`
- **Create:** `cmd/harness-router/images_sandbox_test.go`

## Steps
1. Get the sign-off; record it in `../decisions.md`.
2. Write the failing tests. Mark the assertion decision superseded, with the date of this phase.

## Success Criteria
- [ ] Images, loader and `cmd` tests pass on `ubuntu-latest` and `macos-latest`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && git diff --quiet e52e643 -- cmd/harness-router/images_characterization_test.go cmd/harness-router/images_cli_characterization_test.go && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestImagesPrivateNeedsVerifiedWorker|TestImagesVerifyLazilyPerWorker|TestCharacterizationPrivateImageLocalVoter)$' ./cmd/harness-router) && grep -q -- '--- PASS: TestImagesPrivateNeedsVerifiedWorker' <<<"$out" && grep -q -- '--- PASS: TestImagesVerifyLazilyPerWorker' <<<"$out" && grep -q -- '--- PASS: TestCharacterizationPrivateImageLocalVoter' <<<"$out" && make test`

## Risks
- Users whose `sandbox-exec` fails the probe lose private image turns → the release note says so, and `doctor` names the failed probe step.
- C2 may move the image-job error mapping out of `internal/ingress/native.go` → use the file that sets `PrivacyBlocked` for image jobs at that point.
