---
phase: 3
title: "add-ci-and-release-workflow"
status: completed
priority: P1
effort: "4h"
depends_on: [2]
---

# Phase 3: Add CI and the release workflow

## Overview
Add CI for every push and a tag-driven release that produces `v0.2.0`, with a guard that the rebuilt pins match the committed ones before anything is published.

## Files
- **Create:** `.github/workflows/ci.yml`
- **Create:** `.github/workflows/release.yml`
- **Modify:** `go.mod` (`toolchain` line), `package.json` (version `0.2.0`; `files` trimmed to wrapper files), `.claude-plugin/plugin.json`, `.codex-plugin/plugin.json` (version `0.2.0`)
- **Modify:** `vendor/release-url.txt` → `https://github.com/ryanhelms/harness-router/releases/download/v0.2.0`
- **Modify:** `references/vendoring.md` (release steps for the new repository), then `vendor/checksums.json` and `.mcp.json` (regenerated)

## Steps
1. `ci.yml`: on push and pull request, set up Go from `go.mod` and Python 3.9+, then run `make test`, `make dist`, `make check-release`. `make dist` with no `BASE_URL` falls back to `vendor/release-url.txt`; `check-release` sets `HARNESS_ROUTER_TEST_DIST` itself.
2. `release.yml`: on tags `v*`, with `permissions: contents: write` and `env: GH_TOKEN: ${{ github.token }}`:
   1. `make dist BASE_URL=https://github.com/ryanhelms/harness-router/releases/download/${tag}`.
   2. `git diff --exit-code -- vendor/checksums.json .mcp.json` so a rebuild that differs from the committed pins fails before publishing.
   3. `gh release create ${tag}` with the six binaries, `checksums.json` and both archives.
3. Make every embedded or stamped edit now, before building: the `toolchain` line in `go.mod`, versions, the trimmed `package.json` `files` list (wrapper files only, so the thin archive needs no hand edit later), `vendor/release-url.txt` and `references/vendoring.md`.
4. Run `make dist` with the pinned toolchain and commit the regenerated `vendor/checksums.json` and `.mcp.json` together with step 3 (ask first: these are pin files).
5. Freeze: between this `make dist` and the tag, nothing under `references/`, `scripts/`, `skills/`, `assets/`, `adapters/`, `cmd/` or `internal/` changes, and neither do `bundle.go`, `go.mod`, `go.sum` or `package.json`.
6. Ask the user before pushing the `v0.2.0` tag.

## Tests
- [ ] CI passes on the pull request that adds it.
- [ ] Locally, `make dist && make check-release && git diff --exit-code -- vendor/checksums.json .mcp.json` passes after the commit.

## Success Criteria
- [ ] Release `v0.2.0` lists six binaries, `checksums.json`, `harness-router-bundle.tar.gz` and `harness-router-thin.tar.gz`.
- [ ] The release job's pin-diff step passed.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && gh release view v0.2.0 --json assets --jq '.assets | length'` prints `9`

## Risks
- CI builds differ from local pins → the pinned toolchain; if the guard still fails, upload the locally built `dist/` assets by hand as `references/vendoring.md` describes.
