---
phase: 8
title: "add-plugin-validate-and-pack"
status: pending
priority: P2
effort: "1d"
depends_on: []  # D1 Phase 7 creates plugin_command.go
---

# Phase 8: Add `plugin validate` and `plugin pack`

## Overview
A plugin package is a directory with `plugin.json`:
- `manifest`: the SDK `Manifest`;
- `command`: an `argv` whose first element is a file inside the package, or one of the allowed interpreters `node` or `python3`, found on `PATH=/usr/bin:/bin:/usr/local/bin:/opt/homebrew/bin` at load;
- optional `eval/` (D1 Phase 7's format).

`plugin validate <dir>` checks:
- the manifest validates;
- every file is inside the directory, with no symlinks or hard links;
- no file is group- or world-writable;
- size caps hold: 64 MiB in total, 10 000 files.

`plugin pack <dir> -o <file>.tar.gz` writes a deterministic archive (sorted names, zero times, uid and gid 0, normalised modes) and prints its SHA-256: the pin a user installs with.

## Tests (write first)
- [ ] `TestPackDeterministic`: two packs of the same tree, with different mtimes, have the same SHA-256.
- [ ] `TestValidateRefuses`: a symlink, `../` in the command, a world-writable file, an invalid manifest, a missing command.
- [ ] `TestValidateExample`: `sdk/examples/go/keyword-voter` with its built binary validates.

## Files
- **Create:** `internal/kernel/install/validate.go`
- **Create:** `internal/kernel/install/pack.go`
- **Create:** `internal/kernel/install/pack_test.go`
- **Modify:** `cmd/harness-router/plugin_command.go` (`validate`, `pack`)

## Steps
1. Write the failing tests.
2. Standard library only: `archive/tar`, `compress/gzip`, `crypto/sha256`.

## Success Criteria
- [ ] Install tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestPack|TestValidate)' ./internal/kernel/install) && grep -q -- '--- PASS: TestPackDeterministic' <<<"$out" && grep -q -- '--- PASS: TestValidateRefuses' <<<"$out" && make test`

## Risks
- The pin covers the package, not the interpreter → `doctor` names the interpreter path and version for `node` and `python3` commands.
