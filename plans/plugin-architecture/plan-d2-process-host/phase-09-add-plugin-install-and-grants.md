---
phase: 9
title: "add-plugin-install-and-grants"
status: pending
priority: P1
effort: "1d"
depends_on: [3, 5, 7, 8]
---

# Phase 9: Add `plugin install`, grants and removal

## Overview
`plugin install <archive> --pin sha256:<hex>`:
1. The archive's SHA-256 must equal the pin, and the pin must not be revoked.
2. Unpack safely into `<home>/plugins/<id>/pkg`: no absolute paths, no `..`, no links, size caps. Directories are 0500 and files 0400 (0500 for the command).
3. Run `initialize` and `register` once, through the process host with no grants and under Phase 7's file confinement, and store the registration snapshot.
4. Record the plugin in `<home>/plugins/installed.json` (mode 0600): ID, version, pin, tree digest, `argv`, snapshot, `grants: []`, tier third-party, mode `shadow`.

Other commands:
- `plugin grant <id> <grant>` and `plugin revoke-grant <id> <grant>` change grants. `prompt.private` is refused for every process plugin.
- `plugin remove <id>` deletes the package, its record, its rollout entry and its verify receipts.

The install record is local, like the rollout file. A remote policy store can never install, grant or promote.

## Tests (write first)
- [ ] `TestInstallPinMismatch`, `TestInstallRevoked`: nothing is unpacked.
- [ ] `TestInstallUnsafeArchive`: `../x`, `/etc/x`, a symlink and a hard link each refuse the archive and leave no files.
- [ ] `TestInstallRecord`: the record holds the snapshot, no grants, and mode 0600.
- [ ] `TestGrantRefusesPrivate`: `plugin grant <id> prompt.private` fails.
- [ ] `TestRemoveCleansUp`.

## Files
- **Create:** `internal/kernel/install/install.go`
- **Create:** `internal/kernel/install/registry.go` (`installed.json`)
- **Create:** `internal/kernel/install/install_test.go`
- **Modify:** `cmd/harness-router/plugin_command.go` (`install`, `grant`, `revoke-grant`, `remove`)

## Steps
1. Write the failing tests.
2. Unpack into a temp directory beside the target, then rename; a failed install leaves nothing.

## Success Criteria
- [ ] Install tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestInstall|TestGrant|TestRemove)' ./internal/kernel/install) && grep -q -- '--- PASS: TestInstallUnsafeArchive' <<<"$out" && grep -q -- '--- PASS: TestGrantRefusesPrivate' <<<"$out" && make test`

## Risks
- Install runs untrusted code for the snapshot → no grants, a clean environment, the restart limits and file confinement (Phase 7); it never reaches the trust records.
