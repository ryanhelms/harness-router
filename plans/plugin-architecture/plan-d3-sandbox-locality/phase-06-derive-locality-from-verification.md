---
phase: 6
title: "derive-locality-from-verification"
status: pending
priority: P1
effort: "1d"
depends_on: [4, 5]
---

# Phase 6: Set `LocalVerified` only from a verification

## Overview
- **Loader:** `Entry.Locality` may no longer say `LocalVerified` for a non-internal entry. A new `Entry.Sandbox` holds a `sandbox.Verification`. The loader sets `LocalVerified` only when it passes **and** its plugin ID equals the entry's ID. Images' asserted locality stays behind one named, temporary exception, `assertedLocal: images`, until Phase 11 removes it.
- **Process host:** every third-party process is already confined (Phase 4). If a manifest claims `local-verified`, the host sets `DenyNetwork`, verifies that exact spec and sets `Sandbox`. If verification fails, the plugin loads as `network` and `doctor` says why. Install's registration snapshot (D2 Phase 7) also runs with `DenyNetwork` when the manifest claims local.

## Tests (write first)
- [ ] `TestLocalityOnlyFromVerification`: a private or third-party entry that sets `LocalVerified` is refused; a passing `Verification` gives `LocalVerified`; a failed one gives `network`.
- [ ] `TestVerificationWrongPlugin`: a passing `Verification` made for plugin A is refused on plugin B's entry.
- [ ] `TestProcessClaimedLocalSandboxed`: the example voter with a `local-verified` manifest loads `LocalVerified`; with verification forced to fail it loads `network`.
- [ ] `TestManifestCannotClaimLocal`: a manifest claim alone never changes locality.

## Files
- **Modify:** `internal/kernel/loader/loader.go`
- **Modify:** `internal/kernel/loader/loader_test.go`
- **Modify:** `internal/kernel/process/host.go`
- **Create:** `internal/kernel/process/locality_test.go`

## Steps
1. Write the failing tests.
2. `LocalVerified` gives a third-party plugin nothing more than a `doctor` line in D: D1 Phase 1 keeps private data from it.

## Success Criteria
- [ ] Loader and process tests pass on `ubuntu-latest` and `macos-latest`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestLocalityOnlyFromVerification|TestVerificationWrongPlugin|TestProcessClaimedLocalSandboxed|TestManifestCannotClaimLocal)$' ./internal/kernel/loader ./internal/kernel/process) && grep -q -- '--- PASS: TestLocalityOnlyFromVerification' <<<"$out" && grep -q -- '--- PASS: TestVerificationWrongPlugin' <<<"$out" && grep -q -- '--- PASS: TestProcessClaimedLocalSandboxed' <<<"$out" && make test`

## Risks
- The temporary images exception outlives D → Phase 11 deletes it, and `TestNoAssertedLocality` keeps it deleted.
