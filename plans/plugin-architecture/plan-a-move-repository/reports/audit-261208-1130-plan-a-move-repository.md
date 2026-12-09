# Audit: Plan A, move the repository

Auditor: independent clean-context subagent · 2026-12-08 · Verdict: **revise-before-cook** (1 critical, 2 high, 6 medium, 4 low)

> The sequence is right, but CI fails on its first run because check-release needs archives that make release does not build, the release workflow's checksum guard can never fail, and the collaborator controlLogix loses binary downloads once they come from the new private repository.

| Sev | Phase | Finding | Fix |
|---|---|---|---|
| CRITICAL | 3 | `make check-release` opens `dist/harness-router-{bundle,thin}.tar.gz` (packaging/release_test.go:86), which only `make dist` builds, so CI fails on every push. | CI runs `make test`, `make dist`, `make check-release`. |
| HIGH | 3 | `release.py build()` writes the same manifest to `vendor/checksums.json` and `dist/release/checksums.json`, so comparing them can never fail. | After `make dist`, run `git diff --exit-code -- vendor/checksums.json .mcp.json`. |
| HIGH | 3 | Downloads move to a new private repository the marketplace collaborator controlLogix cannot read (ensure-binary.sh:57-61). | Grant read access (ask first); update README.md:16 and mcp-configuration.md; test a collaborator install. |
| MEDIUM | 4 | Marketplace root `go.work` still names `./plugins/harness-router`; root README calls the plugin in-tree. | Delete `go.work` and update the root README in Phase 4. |
| MEDIUM | 2 | `make release` rewrites ask-first pin files; the success check reads `bin/harness-router`, which `make release` does not build; no baseline. | Restore pins after the build; capture `version --json` before; run `make build`. |
| MEDIUM | 3 | Editing embedded files after `make dist` makes the committed pins stale. | Freeze embedded inputs between `make dist` and the tag. |
| MEDIUM | 3 | release.yml lacks `contents: write` and `GH_TOKEN`. | Add both. |
| MEDIUM | 4 | A hand-trimmed marketplace `package.json` drifts from the release. | Trim `package.json` in the router repository in Phase 3, before `make dist`. |
| MEDIUM | 1, 4 | Merge step conflicts with "Never: merge pull requests"; Phase 4 replaces an ask-first directory without asking. | User merges the PR; Phase 4 asks first. |
| LOW | plan | Seams wrongly say `make test` fails before the rename. | Corrected. |
| LOW | 2 | `ensure-binary.ps1:86` has the same fallback. | Name both scripts. |
| LOW | 1 | Plans are untracked, not on the docs branch. | Commit them first. |
| LOW | 4 | `scripts/vendor.sh` skips harness-router; 0.1.2 check has no command. | Note manual refresh; give the command. |

## Disposition
All findings applied to the plan files on 2026-12-08.
