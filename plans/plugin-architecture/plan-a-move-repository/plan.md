---
title: "Move Harness Router to its own repository"
status: completed
goal: "ryanhelms/harness-router builds, tests and releases the router, and the marketplace installs it through a thin pinned wrapper."
created: 2026-12-08
mode: default
---

# Move Harness Router to its own repository

## Goal
`ryanhelms/harness-router` builds, tests and releases the router, and the marketplace installs it through a thin pinned wrapper.

## Approach
Split `plugins/harness-router` out of the marketplace with its history, rename the Go module to `github.com/ryanhelms/harness-router`, add CI and a tag-driven release workflow, then replace the marketplace plugin directory with the `make thin` output pinned to the first release from the new repository (`v0.2.0`). The thin-wrapper path in `scripts/ensure-binary.sh` already accepts any GitHub release URL. Design: `design/plugin-architecture.md`, "Repository move".

## Success Criteria
- [ ] The new repository's history contains the router's existing commits.
- [ ] No `.go` file imports `github.com/ryanhelms/marketplace/plugins/harness-router`.
- [ ] CI runs `make test`, `make dist` and `make check-release` on every push and passes.
- [ ] Marketplace collaborators can download the binary from the new private repository.
- [ ] Release `v0.2.0` holds six binaries, `checksums.json` and both plugin archives.
- [ ] A fresh install from the marketplace downloads the `v0.2.0` binary and `harness-router version` prints `0.2.0`.
- [ ] Installs pinned to `harness-router-0.1.2` still download.

## Definition of Done
- test_suite_passes: make -C ~/GitHub/ryanhelms/harness-router test
- cmd_exits_zero: make -C ~/GitHub/ryanhelms/harness-router dist check-release
- shell: cd ~/GitHub/ryanhelms/harness-router && test -z "$(grep -rl 'ryanhelms/marketplace/plugins/harness-router' --include='*.go' --include='*.py' .)"
- shell: cd ~/GitHub/ryanhelms/marketplace && sh scripts/check-harness-router-pins.sh
- manual_confirm: Marketplace install of harness-router@ryanhelms prints version 0.2.0 from a clean HARNESS_ROUTER_HOME

## Test Seams
Phases 1–3 run in the router clone `~/GitHub/ryanhelms/harness-router`. Phase 4 runs in the marketplace clone `~/GitHub/ryanhelms/marketplace`. Every command below names its directory.
- `make -C ~/GitHub/ryanhelms/harness-router test` - passes on the old module path too; Phase 2's real check is the old-path grep - needs Go 1.23+
- `make -C ~/GitHub/ryanhelms/harness-router dist check-release` - fails in CI until Phase 3 adds the workflow - needs Python 3.9+
- `cd ~/GitHub/ryanhelms/marketplace && sh scripts/check-harness-router-pins.sh` - missing until Phase 4 lands - needs `gh` with read access

## Out of Scope
- Any kernel or plugin refactor - Plan B onwards.
- Making the repository public - Plan D.
- Automated marketplace pull requests from the release workflow - by hand until a token decision is made.

## Phases

| # | Phase | Status | Depends on | Effort |
|---|---|---|---|---|
| 1 | [create-repository-with-history](phase-01-create-repository-with-history.md) | completed | - | 1h |
| 2 | [rename-go-module](phase-02-rename-go-module.md) | completed | 1 | 2h |
| 3 | [add-ci-and-release-workflow](phase-03-add-ci-and-release-workflow.md) | completed | 2 | 4h |
| 4 | [replace-marketplace-wrapper](phase-04-replace-marketplace-wrapper.md) | completed | 3 | 3h |

## Constraints
- `CGO_ENABLED=0`, `GOWORK=off`, `-mod=readonly`; six targets.
- `harness-router-0.1.x` releases and tags in `ryanhelms/marketplace` stay untouched.
- Repository creation, pushes, tags and releases need the user's approval (see `../decisions.md`).

## Risks
- Open branches touching `plugins/harness-router` break after the rename → land or rebase them before Phase 2; list them with `git branch -r --contains` checks first.
- Wrapper points at a release missing an asset → Phase 4 adds a pin-check script.
- Private repository blocks `go get` for plugin authors → acceptable until Plan D makes it public.
- Collaborators lose binary downloads → Phase 1 grants read access; Phase 4 tests a collaborator install.

## Audit
- `reports/audit-261208-1130-plan-a-move-repository.md` (revise-before-cook; all findings applied 2026-12-08)

## References
- Design: `design/plugin-architecture.md`
- Vendoring modes: `plugins/harness-router/references/vendoring.md`
- Roadmap: `../roadmap.md`
