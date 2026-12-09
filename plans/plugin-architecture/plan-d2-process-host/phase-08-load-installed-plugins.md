---
phase: 8
title: "load-installed-plugins"
status: pending
priority: P1
effort: "1d"
depends_on: [4, 7]  # also D1 Phase 11 and D3 Phase 4
---

# Phase 8: Load installed plugins in the daemon

## Overview
At daemon start, for each installed plugin that `plugins.disabled` does not list:
1. check the pin against the revocation list;
2. re-hash the package tree against the recorded digest;
3. build a process entry with the user's grants, launched through the confined launcher (D3 Phase 4).

Enabling, disabling, installing or upgrading a plugin needs a restart, as for linked plugins. A failure skips that plugin, logs why without content, and shows in `doctor`; the other plugins load.

The plugin identity is now ID, version **and pin**. D1 Phase 10's `LiveIn` compares the rollout entry and the receipt with that identity on every load and every `reload`. So a plugin whose installed pin differs from the promoted one runs in shadow until it is verified again.

`reload` re-reads `rollout.json` (D1 Phase 11) and `quarantine.json`. `plugin unquarantine <id>` removes the plugin's entry from `quarantine.json`, and the change applies at the next `reload`.

`doctor` and `plugin list` show, for each plugin: tier, pin, grants, locality, mode, workspaces, quarantine and the interpreter for `node` or `python3` commands.

## Tests (write first)
- [ ] `TestInstalledVoterLoadsInShadow`: an installed example voter gets shadow calls and changes no decision.
- [ ] `TestUpgradeReturnsToShadow`: a voter promoted in workspace A, then upgraded to a new pin, runs in shadow in A until a new `plugin verify` passes for the new pin.
- [ ] `TestInstalledRevokedPinRefused`: a pin added to the list (through `revocation.SetForTest`) stops the plugin loading at the next start; the daemon still starts.
- [ ] `TestInstalledTreeTampered`: a changed file in `pkg/` stops the plugin loading.
- [ ] `TestInstalledDisabled`: `plugins.disabled: [<id>]` starts no process.
- [ ] `TestUnquarantineOnReload`.

## Files
- **Create:** `cmd/harness-router/plugins_installed.go`
- **Create:** `cmd/harness-router/plugins_installed_test.go`
- **Modify:** `cmd/harness-router/plugins.go` (append installed entries)
- **Modify:** `cmd/harness-router/plugin_command.go` (`list`, `unquarantine`)
- **Modify:** `cmd/harness-router/main.go` (`reload` re-reads `quarantine.json`; `doctor` plugin section)

## Steps
1. Write the failing tests. The `cmd` tests launch from a router binary copied under the test's router home, at `<home>/bin/<target>/<sha>/harness-router`, as a real install has it.
2. Close every process at shutdown through `Loaded.Close`.

## Success Criteria
- [ ] `cmd` tests pass with `-race`; no plugin process outlives the test.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestInstalled|TestUpgradeReturnsToShadow|TestUnquarantineOnReload)' ./cmd/harness-router) && grep -q -- '--- PASS: TestInstalledVoterLoadsInShadow' <<<"$out" && grep -q -- '--- PASS: TestUpgradeReturnsToShadow' <<<"$out" && grep -q -- '--- PASS: TestInstalledRevokedPinRefused' <<<"$out" && grep -q -- '--- PASS: TestInstalledTreeTampered' <<<"$out" && make test`

## Risks
- Hashing large packages slows start → the cap is 64 MiB; hash in parallel with other start-up work.
