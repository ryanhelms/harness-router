---
phase: 4
title: "replace-marketplace-wrapper"
status: completed
priority: P1
effort: "3h"
depends_on: [3]
---

# Phase 4: Replace the marketplace wrapper

## Overview
In the marketplace repository, replace the source tree in `plugins/harness-router` with the thin wrapper from release `v0.2.0`, remove the Go workspace that pointed at it, and add a check that every pinned asset downloads with the right digest.

## Files
- **Modify:** `plugins/harness-router/` (replaced by the extracted `harness-router-thin.tar.gz`)
- **Create:** `scripts/check-harness-router-pins.sh`
- **Delete:** `go.work` (it names `./plugins/harness-router`, which no longer has a `go.mod`)
- **Modify:** `README.md` (router source now lives in `ryanhelms/harness-router`)

## Steps
1. Ask the user before replacing `plugins/harness-router` (an ask-first path).
2. On a marketplace branch, remove `plugins/harness-router` and extract `harness-router-thin.tar.gz` from release `v0.2.0` in its place. Do not edit `package.json` by hand; Phase 3 trimmed it at the source.
3. Confirm the wrapper holds manifests, hooks, skills, scripts, `vendor/checksums.json`, `vendor/release-url.txt` and `.mcp.json`, and no `cmd/`, `internal/` or `go.mod`.
4. Delete `go.work`; update the root README.
5. Write `scripts/check-harness-router-pins.sh [checksums.json] [release-url]`: default to the wrapper's files, download each target with `gh release download`, compare SHA-256, exit non-zero on any mismatch.
6. Install from the branch in a clean `HARNESS_ROUTER_HOME` with Claude Code and Codex in isolated profiles, and with a collaborator account, then run `harness-router version`.
7. Check old installs: `git show harness-router-0.1.2:plugins/harness-router/vendor/checksums.json > /tmp/pins-0.1.2.json` and run the pin check with that file and the `harness-router-0.1.2` release URL.
8. Note in the README that refreshing the wrapper stays manual (extract the thin archive); `scripts/vendor.sh` does not handle it.

## Tests
- [ ] Pin check passes for `v0.2.0` and for `harness-router-0.1.2`.
- [ ] `ensure-binary.sh` prints a path whose binary reports `0.2.0`.

## Success Criteria
- [ ] `plugins/harness-router` contains no Go source; `go.work` is gone.
- [ ] Marketplace install works for Claude Code, Codex and a collaborator account from clean profiles.

## Verify
`cd ~/GitHub/ryanhelms/marketplace && sh scripts/check-harness-router-pins.sh && test ! -d plugins/harness-router/internal && test ! -f go.work`

## Risks
- Claude Code or Codex caches the old plugin directory → test in an isolated profile.
