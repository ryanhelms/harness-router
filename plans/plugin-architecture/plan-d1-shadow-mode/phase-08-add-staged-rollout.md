---
phase: 8
title: "add-staged-rollout"
status: pending
priority: P1
effort: "1d"
depends_on: [5, 7]
---

# Phase 8: Promote a voter to live for one workspace

## Overview
Rollout state lives in a local file, `<home>/plugins/rollout.json` (mode 0600), not in the pluggable policy backend, so a remote policy store can never promote code. Each entry: plugin ID, identity, mode (`shadow` or `live`) and the workspaces where it is live.

- `plugin promote <id> --workspace <path>` refuses unless a passing verify receipt exists for the same identity. The path is resolved with `EvalSymlinks`.
- `plugin demote <id>` returns it to shadow everywhere.
- The daemon reads the file at start and on `reload`.

On a turn in a listed workspace, the live plugin voter joins the voter list **after** the configured decision models (default; see open decisions), and Phase 4's kernel checks apply to its verdict. In every other workspace it stays in shadow. A live voter still never sees a private or local-only turn.

## Tests (write first)
- [ ] `TestLiveVoterOneWorkspaceOnly`: promoted for workspace A, the plugin's verdict routes a turn in A when the decision models give no valid answer; the same turn in workspace B is unchanged and the plugin only gets a shadow call.
- [ ] `TestPromoteNeedsVerify`: no receipt, a failed receipt, or a receipt for another version all refuse promotion.
- [ ] `TestLiveVoterNeverPrivate`: a private turn in workspace A reaches no plugin voter.
- [ ] `TestLiveVerdictChecked`: a live `local` verdict for a prompt with a routing directive is refused.
- [ ] A missing or malformed `rollout.json` means every non-internal voter is in shadow (fail closed).

## Files
- **Create:** `internal/kernel/rollout/rollout.go` (file format, load, save, `LiveIn(workspace)`)
- **Create:** `internal/kernel/rollout/rollout_test.go`
- **Modify:** `internal/router/plugin_voters.go` (live voters per workspace; shadow excludes them)
- **Modify:** `cmd/harness-router/plugin_command.go` (`promote`, `demote`, `list`)
- **Create:** `cmd/harness-router/live_voter_test.go`

## Steps
1. Write the failing tests.
2. Writes use a temp file and rename in the same directory, mode 0600.
3. `doctor` and `plugin list` show each plugin's mode and workspaces.

## Success Criteria
- [ ] Rollout, router and `cmd` tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestLiveVoter|TestPromoteNeedsVerify|TestLiveVerdictChecked)' ./cmd/harness-router ./internal/kernel/rollout) && grep -q -- '--- PASS: TestLiveVoterOneWorkspaceOnly' <<<"$out" && grep -q -- '--- PASS: TestPromoteNeedsVerify' <<<"$out" && grep -q -- '--- PASS: TestLiveVoterNeverPrivate' <<<"$out" && make test`

## Risks
- "After the decision models" means a live plugin rarely decides → that is the safe default; the order and whether promotion relocks routing are open decisions for the user.
