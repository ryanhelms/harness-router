---
phase: 4
title: "confine-plugin-processes"
status: pending
priority: P1
effort: "1d"
depends_on: [3]
---

# Phase 4: Run every third-party process confined

## Overview
Every process plugin runs as the user. Unconfined, it could promote itself in `rollout.json`, add grants in `installed.json`, forge a receipt, or read the router token in `<home>/.env` and call the router's loopback API. So the process host now starts every third-party process through `sandbox.Command`, whatever locality it claims:
- **Writes:** only a fresh scratch directory outside the router home (`$TMPDIR/harness-router-<id>-<random>`, 0700, removed on exit), plus `/dev/null`. `HOME` and `TMPDIR` point at it.
- **Reads:** the plugin's own `pkg/`, system paths, the resolved interpreter prefix, the scratch directory and the router binary. Nothing else in the user's home or the router home: not `.ssh`, `.aws`, `.claude`, `.codex`, shell rc files, source trees, `.env` or the trust records.
- **Processes:** no exec outside the target and interpreter; no LaunchServices, `launchctl` or session bus (Phase 1).
- **Network:** open for a `network` claim; Phase 6 adds the verified deny for a local claim.
- **Unavailable:** where confinement is unavailable (Windows, Linux without Landlock, an architecture without a filter), no third-party plugin starts, and `doctor` says why. This is fail closed, and an open decision.

A test plugin, `escape`, tries every way out and reports what worked.

## Tests (write first)
Every test launches from a router binary copied under the test's router home, at `<home>/bin/<target>/<sha>/harness-router`, as a real install has it.
- [ ] `TestConfinedCannotWriteTrustRecords`: writes to `rollout.json`, `installed.json` and a receipt fail; the files are unchanged.
- [ ] `TestConfinedCannotReadRouterHome`: reading `<home>/.env` fails; reading its own `pkg/` succeeds.
- [ ] `TestConfinedCannotReadUserHome`: reading a marker file in a fake `$HOME` that the test sets up fails, on both platforms.
- [ ] `TestConfinedCannotSpawnOutside` (darwin): `open -a Terminal x.command` and `launchctl submit` fail, and the marker file they would create does not appear.
- [ ] `TestConfinedNoSessionBus` (linux): a `network` plugin's `socket(AF_UNIX)` fails, so it cannot reach `/run/user/<uid>/bus`.
- [ ] `TestConfinedScratchOnly` and `TestConfinementUnavailableFailsClosed`.

## Files
- **Modify:** `internal/kernel/process/host.go` (always launch through `sandbox.Command`)
- **Create:** `internal/kernel/process/confine_test.go`
- **Create:** `internal/kernel/process/testdata/escape/main.go`

## Steps
1. Write the failing tests. `TestMain` builds `escape` with `GOWORK=off CGO_ENABLED=0 go build -mod=readonly`.
2. Never widen the read list for one plugin; only system paths and resolved interpreter prefixes are allowed.

## Success Criteria
- [ ] `make test-sandbox` passes on `ubuntu-latest` and `macos-latest`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestConfine' ./internal/kernel/process) && grep -q -- '--- PASS: TestConfinedCannotWriteTrustRecords' <<<"$out" && grep -q -- '--- PASS: TestConfinedCannotReadRouterHome' <<<"$out" && grep -q -- '--- PASS: TestConfinedCannotReadUserHome' <<<"$out" && grep -Eq -- '--- PASS: TestConfined(CannotSpawnOutside|NoSessionBus)' <<<"$out" && make test`

## Risks
- A `network` plugin can still send what it may read (system paths, its own package) → the design's trust note stands: a pin proves which bytes run, not that they are safe.
