---
phase: 1
title: "create-repository-with-history"
status: completed
priority: P1
effort: "1h"
depends_on: []
---

# Phase 1: Create the repository with history

## Overview
Create a private `ryanhelms/harness-router`, push the router's history into it, and give marketplace collaborators read access so binary downloads keep working.

## Files
- **Create:** the new repository (outside the marketplace tree)
- **Modify:** none in the marketplace
- **Delete:** none

## Steps
1. Commit `plans/harness-router-plugin-architecture/` to branch `docs/harness-router-plugin-architecture`, push it and open a pull request (ask first). The user merges it; wait. It carries `design/plugin-architecture.md`, which must move with the router.
2. Ask the user to approve creating the private repository and granting read access to the marketplace's collaborators (today `controlLogix`). Do not continue without approval.
3. On an up-to-date marketplace `main`: `git subtree split --prefix=plugins/harness-router -b harness-router-split`.
4. `gh repo create ryanhelms/harness-router --private --description "Harness Router"`.
5. `git push git@github.com:ryanhelms/harness-router.git harness-router-split:main`.
6. Grant each marketplace collaborator read access: `gh api -X PUT repos/ryanhelms/harness-router/collaborators/<login> -f permission=pull`.
7. Clone it to `~/GitHub/ryanhelms/harness-router` and check that `go.mod`, `cmd/`, `internal/`, `scripts/` and `design/` sit at the root.
8. Delete the local `harness-router-split` branch.

## Tests
- [ ] `git log --oneline` in the new clone lists the commits that touched `plugins/harness-router`.
- [ ] No marketplace-only paths (`plugins/agent-bus`, `.claude-plugin/marketplace.json`) exist in the new repository.
- [ ] `gh api repos/ryanhelms/harness-router/collaborators --jq '.[].login'` lists every marketplace collaborator.

## Success Criteria
- [ ] Private repository exists with `main` holding the split history and `design/plugin-architecture.md`.
- [ ] Marketplace working tree unchanged apart from the merged docs pull request.

## Verify
`git -C ~/GitHub/ryanhelms/harness-router ls-files go.mod cmd/harness-router/main.go design/plugin-architecture.md | wc -l` prints `3`

## Risks
- Split from a stale `main` drops recent commits → fetch and fast-forward `main` first.
