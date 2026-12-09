---
phase: 6
title: "add-plugin-validate-and-pack"
status: pending
priority: P2
effort: "1d"
depends_on: [2]  # the example builds with serve; plugin_command.go wiring waits for Phase 7
---

# Phase 6: Add package validation, packing and the example's package files

## Overview
A plugin package is a directory with `plugin.json`:
- `manifest`: the SDK `Manifest`;
- `command`: an `argv` whose first element is either a file inside the package, or `node` or `python3`. An interpreter is found on `PATH=/usr/bin:/bin:/usr/local/bin:/opt/homebrew/bin`, or at an absolute path the user gives at install with `--interpreter` (for nvm or pyenv installs). The resolved interpreter path is stored in the install record, and D3 Phase 4 allows its prefix.
- optional `eval/` (D1 Phase 8's format).

`install.Validate(dir)` checks:
- the manifest validates;
- every file is inside the directory, with no symlinks or hard links;
- no file is group- or world-writable;
- size caps hold: 64 MiB in total, 10 000 files.

`install.Pack(dir, out)` writes a deterministic archive (sorted names, zero times, uid and gid 0, normalised modes) and returns its SHA-256: the pin a user installs with. Phase 7 adds the `plugin validate` and `plugin pack` commands.

Add the example's package files here, so D2 Phases 6–8 and D3 can use them: `sdk/examples/go/keyword-voter/plugin.json` and `eval/rules.jsonl`.

## Tests (write first)
- [ ] `TestPackDeterministic`: two packs of the same tree, with different mtimes, have the same SHA-256.
- [ ] `TestValidateRefuses`: a symlink, `../` in the command, a world-writable file, an invalid manifest, a missing command.
- [ ] `TestValidateExample`: a temp copy of `sdk/examples/go/keyword-voter`, with its binary built into the copy (`GOWORK=off CGO_ENABLED=0 go build -mod=readonly`), validates.

## Files
- **Create:** `internal/kernel/install/validate.go`
- **Create:** `internal/kernel/install/pack.go`
- **Create:** `internal/kernel/install/pack_test.go`
- **Create:** `sdk/examples/go/keyword-voter/plugin.json`
- **Create:** `sdk/examples/go/keyword-voter/eval/rules.jsonl`

## Steps
1. Write the failing tests.
2. Standard library only: `archive/tar`, `compress/gzip`, `crypto/sha256`.

## Success Criteria
- [ ] Install tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestPack|TestValidate)' ./internal/kernel/install) && grep -q -- '--- PASS: TestPackDeterministic' <<<"$out" && grep -q -- '--- PASS: TestValidateRefuses' <<<"$out" && grep -q -- '--- PASS: TestValidateExample' <<<"$out" && make test`

## Risks
- The pin covers the package, not the interpreter → `doctor` names the interpreter path and version for `node` and `python3` commands.
