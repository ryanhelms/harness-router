---
phase: 2
title: "rename-go-module"
status: completed
priority: P1
effort: "2h"
depends_on: [1]
---

# Phase 2: Rename the Go module

## Overview
Change the module path to `github.com/ryanhelms/harness-router`. This is one mechanical change across most `.go` files; it exceeds the five-file guideline because splitting it would leave the build broken between pull requests.

## Files
- **Modify:** `go.mod`
- **Modify:** every file listed by `grep -rl 'ryanhelms/marketplace/plugins/harness-router' --include='*.go' .`
- **Modify:** `scripts/release.py` (the `-X …/internal/buildinfo.Source` ldflag; a `.go` grep misses it)
- **Modify:** `README.md`, `references/vendoring.md`, `references/mcp-configuration.md` where they name the old module, the marketplace source tree or "an account that can read ryanhelms/marketplace"

## Steps
1. Build and record a baseline: `make build && bin/harness-router version --json > /tmp/hr-version-before.json`.
2. Set `module github.com/ryanhelms/harness-router` in `go.mod`.
3. Update the `buildinfo.Source` ldflag path in `scripts/release.py`.
4. Replace the old import prefix in every listed `.go` file; review each match by hand, because some are string literals. `gofmt -l .` must print nothing.
5. Keep the `plugins/harness-router` fallback in both `scripts/ensure-binary.sh` and `scripts/ensure-binary.ps1`: pinned-submodule mode still uses it.
6. Update the prose, including README.md:16, to name `ryanhelms/harness-router` and "the repository root".
7. Run `make test`, `make build` and `make release`. Then restore the pins, which Phase 3 commits: `git checkout -- vendor/checksums.json .mcp.json`.

## Tests
- [ ] `make test` passes.
- [ ] `bin/harness-router version --json` matches the baseline in version and features and has a non-empty source stamp.

## Success Criteria
- [ ] No `.go` or `.py` file names the old module path.
- [ ] `vendor/checksums.json` and `.mcp.json` unchanged in this phase's commit.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && make test && test -z "$(grep -rl 'ryanhelms/marketplace/plugins/harness-router' --include='*.go' --include='*.py' .)" && git diff --quiet -- vendor/checksums.json .mcp.json`

## Risks
- Prose edits under `references/` change the embedded bytes → harmless here because pins are restored; Phase 3 rebuilds them.
