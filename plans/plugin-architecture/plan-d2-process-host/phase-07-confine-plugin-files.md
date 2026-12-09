---
phase: 7
title: "confine-plugin-files"
status: pending
priority: P1
effort: "2d"
depends_on: [3, 6]
---

# Phase 7: Confine every third-party process's files

## Overview
Every process plugin runs as the user. Without confinement it could:
- write itself into `rollout.json` as live, or add grants to `installed.json`;
- forge a passing verify receipt;
- read the router token under the router home and call the router's loopback API.

That would defeat shadow mode and user grants, whatever the plugin's locality. So every third-party process runs through `sandbox.Command` with file confinement, whether it claims `network` or `local-verified`. The network deny is added only for a local claim (D3).

The rules:
- **Writes:** only a fresh scratch directory outside the router home (`$TMPDIR/harness-router-<id>-<random>`, 0700, removed on exit), plus `/dev/null`. `HOME` and `TMPDIR` point at it.
- **Reads:** the plugin's own `pkg/` directory, system paths and the interpreter's install prefix. Nothing else under the router home or the user's home.
- **macOS:** profile rules before the kernel's network rule: `(deny file-write*)` with the scratch allowance, and `(deny file-read* (subpath <router home>))` with the `pkg/` allowance after it.
- **Linux:** Landlock through `golang.org/x/sys/unix` (`LandlockRulesetAttr`, `LandlockPathBeneathAttr`, `SYS_LANDLOCK_*`, all in v0.31.0). Read access comes from an allow list of system paths, `/proc/<pid>`, `pkg/` and the interpreter prefix. Write access is the scratch directory only. Truncate rights are added when the ABI reports version 3 or later.
- **Unavailable:** on Windows, on Linux without Landlock, or on an architecture without a filter, third-party plugins do not start, and `doctor` says why (fail closed; open decision).

The process host (Phase 3) and install's registration snapshot (Phase 9) use this launcher for every start.

## Tests (write first)
- [ ] `TestConfinedCannotWriteTrustRecords`: a test plugin that tries to write `rollout.json`, `installed.json` and a verify receipt fails, and the files are unchanged.
- [ ] `TestConfinedCannotReadRouterHome`: reading the router token file fails; reading its own `pkg/` succeeds.
- [ ] `TestConfinedScratchOnly`: writing to `$HOME` and `$TMPDIR` succeeds; writing to the user's real home fails.
- [ ] `TestConfinementUnavailableFailsClosed`: with Landlock reported missing, `process.Entry` refuses to start the plugin.
- [ ] The example Go voter starts and answers under confinement.

## Files
- **Create:** `internal/kernel/sandbox/files_darwin.go`
- **Create:** `internal/kernel/sandbox/files_linux.go` (Landlock)
- **Create:** `internal/kernel/sandbox/files_test.go`
- **Modify:** `internal/kernel/sandbox/sandbox.go` (`Spec.Files`)
- **Modify:** `internal/kernel/process/host.go` (always launch confined)

## Steps
1. Write the failing tests.
2. Probe the Landlock ABI version with `LANDLOCK_CREATE_RULESET_VERSION`; handle only rights the running kernel knows.
3. Resolve every allowed path with `EvalSymlinks` before building rules.

## Success Criteria
- [ ] Confinement tests pass on `ubuntu-latest` and macOS.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestConfine' ./internal/kernel/sandbox ./internal/kernel/process) && grep -q -- '--- PASS: TestConfinedCannotWriteTrustRecords' <<<"$out" && grep -q -- '--- PASS: TestConfinedCannotReadRouterHome' <<<"$out" && grep -q -- '--- PASS: TestConfinementUnavailableFailsClosed' <<<"$out" && make test`

## Risks
- An interpreter installed under the user's home (nvm, pyenv) is outside the read list → its resolved install prefix is added, never the whole home; `doctor` names the prefix.
- Reads are allowed for system paths, so a network plugin can still send what it reads there → the design's trust note stands: a pin proves which bytes run, not that they are safe.
