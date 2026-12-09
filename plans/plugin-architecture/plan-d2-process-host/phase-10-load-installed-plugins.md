---
phase: 10
title: "load-installed-plugins"
status: pending
priority: P1
effort: "1d"
depends_on: [4, 7, 9]  # also D1 Phase 8
---

# Phase 10: Load installed plugins in the daemon

## Overview
At daemon start (enabling, disabling or installing a plugin needs a restart, as for linked plugins), for each installed plugin that `plugins.disabled` does not list:
1. check the pin against the revocation list;
2. re-hash the package tree against the recorded digest;
3. build a process entry with the user's grants; it runs under Phase 7's file confinement.

`reload` re-reads only `rollout.json`, so a promotion or demotion applies without a restart.

A failure skips that plugin, logs why without content, and shows in `doctor`. The other plugins load. Each voter starts in the mode `rollout.json` gives it, shadow by default.

`doctor` and `plugin list` show, for each plugin: tier, pin, grants, locality, mode, workspaces, quarantine, and the interpreter for `node` or `python3` commands. `plugin enable <id>` clears a quarantine.

## Tests (write first)
- [ ] `TestInstalledVoterLoadsInShadow`: an installed example voter gets shadow calls and changes no decision.
- [ ] `TestInstalledRevokedPinRefused`: a pin added to the list after install stops the plugin loading at the next start; the daemon still starts.
- [ ] `TestInstalledNeedsConfinement`: where file confinement is unavailable, no third-party plugin starts and `doctor` says why.
- [ ] `TestInstalledTreeTampered`: a changed file in `pkg/` stops the plugin loading.
- [ ] `TestInstalledDisabled`: `plugins.disabled: [<id>]` starts no process.
- [ ] `TestPluginEnableClearsQuarantine`.

## Files
- **Create:** `cmd/harness-router/plugins_installed.go`
- **Create:** `cmd/harness-router/plugins_installed_test.go`
- **Modify:** `cmd/harness-router/plugins.go` (append installed entries)
- **Modify:** `cmd/harness-router/plugin_command.go` (`list`, `enable`)
- **Modify:** `cmd/harness-router/main.go` (`doctor` adds a plugin section)

## Steps
1. Write the failing tests.
2. Close every process at shutdown through `Loaded.Close`.

## Success Criteria
- [ ] `cmd` tests pass with `-race`; no plugin process outlives the test.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestInstalled|TestPluginEnable)' ./cmd/harness-router) && grep -q -- '--- PASS: TestInstalledVoterLoadsInShadow' <<<"$out" && grep -q -- '--- PASS: TestInstalledRevokedPinRefused' <<<"$out" && grep -q -- '--- PASS: TestInstalledTreeTampered' <<<"$out" && make test`

## Risks
- Hashing large packages slows start → the cap is 64 MiB; hash in parallel with other start-up work.
