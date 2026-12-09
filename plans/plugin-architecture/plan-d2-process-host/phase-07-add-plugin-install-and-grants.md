---
phase: 7
title: "add-plugin-install-and-grants"
status: pending
priority: P1
effort: "1d"
depends_on: [3, 5, 6]  # also D1 Phase 10 (rollout, plugin_command.go) and D3 Phase 4 (confinement)
---

# Phase 7: Add `plugin install`, upgrade, grants and removal

## Overview
`plugin install <archive> --pin sha256:<hex> [--interpreter <path>] [--upgrade]`:
1. The archive's SHA-256 must equal the pin, and the pin must not be revoked.
2. The plugin ID must not be reserved. Reserved IDs are every linked entry (`kernel`, `text`, `image`, `images`) and a fixed list kept beside them. So an installed plugin can never take a linked plugin's extension namespace, private allowlist entry or `<home>/plugins/<id>/` directory, even while that linked plugin is disabled.
3. An ID that is already installed is refused unless `--upgrade` is given. An upgrade replaces the package and sets the plugin's rollout entry back to shadow.
4. Unpack safely into `<home>/plugins/<id>/pkg`: no absolute paths, no `..`, no links, size caps. Directories are 0500 and files 0400 (0500 for the command).
5. Run `initialize` and `register` once, through the confined launcher (D3 Phase 4) with no grants, and store the registration snapshot.
6. Record the plugin in `<home>/plugins/installed.json` (mode 0600): ID, version, pin, tree digest, `argv`, the resolved interpreter, the snapshot, `grants: []` and tier third-party.

Other commands:
- `plugin grant <id> <grant>` and `plugin revoke-grant <id> <grant>`. `prompt.private` is refused for every process plugin.
- `plugin remove <id>` adds `u+w` to the package tree, then deletes it, its record, its rollout entry and its receipt.
- `plugin validate <dir>` and `plugin pack <dir> -o <file>` call Phase 6.

Every write to `installed.json` takes an exclusive `flock` on `installed.json.lock` and replaces the file by temp file and rename. Only the CLI writes it; the daemon only reads it. A remote policy store can never install, grant or promote.

## Tests (write first)
- [ ] `TestInstallPinMismatch`, `TestInstallRevoked`: nothing is unpacked.
- [ ] `TestInstallReservedID`: `images`, `text`, `image` and `kernel` are refused.
- [ ] `TestInstallUnsafeArchive`: `../x`, `/etc/x`, a symlink and a hard link each refuse the archive and leave no files.
- [ ] `TestInstallExistingNeedsUpgrade`, and `TestUpgradeResetsRollout`: a live plugin is in shadow after `--upgrade`.
- [ ] `TestGrantRefusesPrivate`; `TestRemoveCleansUp` (the 0500 and 0400 tree is gone).
- [ ] `TestConcurrentGrants`: two grant commands at once both land.

## Files
- **Create:** `internal/kernel/install/install.go`
- **Create:** `internal/kernel/install/registry.go` (`installed.json`, lock)
- **Create:** `internal/kernel/install/install_test.go`
- **Modify:** `cmd/harness-router/plugin_command.go` (`validate`, `pack`, `install`, `grant`, `revoke-grant`, `remove`)

## Steps
1. Write the failing tests.
2. Unpack into a temp directory beside the target, then rename; a failed install leaves nothing.
3. `install_test.go` has a `TestMain` that calls `sandbox.MaybeRunShim()` first, because the snapshot runs through the shim.

## Success Criteria
- [ ] Install and `cmd` tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestInstall|TestUpgrade|TestGrant|TestRemove|TestConcurrentGrants)' ./internal/kernel/install) && grep -q -- '--- PASS: TestInstallReservedID' <<<"$out" && grep -q -- '--- PASS: TestInstallUnsafeArchive' <<<"$out" && grep -q -- '--- PASS: TestUpgradeResetsRollout' <<<"$out" && grep -q -- '--- PASS: TestGrantRefusesPrivate' <<<"$out" && make test`

## Risks
- Install runs untrusted code for the snapshot → no grants, a clean environment, limits and file confinement; it cannot reach the trust records.
