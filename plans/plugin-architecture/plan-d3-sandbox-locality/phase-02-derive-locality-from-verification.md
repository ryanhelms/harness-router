---
phase: 2
title: "derive-locality-from-verification"
status: pending
priority: P1
effort: "1d"
depends_on: [1]  # also D2 Phase 3
---

# Phase 2: Take locality only from verification

## Overview
- **Loader:** `Entry.Locality` may no longer say `LocalVerified` for a non-internal entry. A new `Entry.Sandbox` holds a `sandbox.Verification`; the loader sets `LocalVerified` only when it passes. Images' asserted locality stays behind one named, temporary exception, `assertedLocal: images`, until Phase 5 removes it.
- **Process host:** every third-party process already runs file-confined (D2 Phase 7). If a manifest claims `local-verified`, the host adds the network deny, verifies that exact spec and sets `Sandbox`. If verification fails, the plugin loads as `network` and `doctor` says why. A plugin that claims `network` stays file-confined, with network. Install's registration snapshot (D2 Phase 9) also runs network-denied when the manifest claims local.
- **CI:** add a `macos-latest` job that runs `go test ./internal/kernel/sandbox ./internal/kernel/process`.

## Tests (write first)
- [ ] `TestLocalityOnlyFromVerification`: a private or third-party entry that sets `LocalVerified` is refused; a passing `Verification` gives `LocalVerified`; a failed one gives `network`.
- [ ] `TestProcessClaimedLocalSandboxed`: the example voter, manifest `local-verified`, runs under the shim and loads `LocalVerified`; with verification forced to fail it loads `network`.
- [ ] `TestManifestCannotClaimLocal`: a manifest claim alone never changes locality.

## Files
- **Modify:** `internal/kernel/loader/loader.go`
- **Modify:** `internal/kernel/loader/loader_test.go`
- **Modify:** `internal/kernel/process/host.go`
- **Create:** `internal/kernel/process/sandbox_test.go`
- **Modify:** `.github/workflows/ci.yml` (`macos-latest` job)

## Steps
1. Write the failing tests.
2. `LocalVerified` gives a third-party plugin nothing more than a `doctor` line in D: D1 Phase 1 keeps private data from it.

## Success Criteria
- [ ] Loader and process tests pass on Linux and macOS.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestLocalityOnlyFromVerification|TestProcessClaimedLocalSandboxed|TestManifestCannotClaimLocal)$' ./internal/kernel/loader ./internal/kernel/process) && grep -q -- '--- PASS: TestLocalityOnlyFromVerification' <<<"$out" && grep -q -- '--- PASS: TestProcessClaimedLocalSandboxed' <<<"$out" && make test`

## Risks
- macOS runner minutes cost more → the job runs only the two sandbox-facing packages.
