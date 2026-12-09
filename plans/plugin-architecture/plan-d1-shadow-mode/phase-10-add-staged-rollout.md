---
phase: 10
title: "add-staged-rollout"
status: pending
priority: P1
effort: "1d"
depends_on: [5, 9]
---

# Phase 10: Promote a voter to live for one workspace

## Overview
Rollout state lives in a local file, `<home>/plugins/rollout.json` (mode 0600). It is not in the pluggable policy backend, so a remote policy store can never promote code. Each entry holds the plugin ID, the identity it was promoted at, the mode (`shadow` or `live`) and its workspaces.

Commands:
- `plugin promote <id> --workspace <path>` refuses unless a passing receipt (Phase 9) exists for the plugin's current identity. The path is resolved with `EvalSymlinks`.
- `plugin demote <id>` returns the plugin to shadow everywhere.
- `plugin list` shows each plugin's mode and workspaces.

`rollout.LiveIn(cwd, identity)` returns live only when all three hold:
- the entry's identity equals the plugin's current identity (ID and version now; the pin too, from D2);
- a passing receipt exists for that identity;
- the turn's working directory is a listed workspace or inside one (`config.Within`, so subdirectories count).

Otherwise the plugin is in shadow. An upgraded plugin therefore falls back to shadow until it is verified again.

On a live turn, the plugin voter joins the voter list **after** the configured decision models (the default; see open decisions). Phase 4's kernel checks apply to its verdict. A live voter still never sees a private or local-only turn.

## Tests (write first)
- [ ] `TestLiveVoterOneWorkspaceOnly`: promoted for workspace A, the plugin's verdict routes a turn in A, and in a subdirectory of A, when the decision models give no valid answer. The same turn in workspace B is unchanged; there the plugin gets only a shadow call.
- [ ] `TestPromoteNeedsVerify`: no receipt, a failed receipt, or a receipt for another version each refuse promotion.
- [ ] `TestLiveNeedsSameIdentity`: after the plugin's version changes, `LiveIn` returns shadow.
- [ ] `TestLiveVoterNeverPrivate`, and `TestLiveVerdictChecked` (a routing directive is refused).
- [ ] A missing or malformed `rollout.json` puts every non-internal voter in shadow (fail closed).

## Files
- **Create:** `internal/kernel/rollout/rollout.go` (format, load, save, `LiveIn`)
- **Create:** `internal/kernel/rollout/rollout_test.go`
- **Modify:** `internal/router/plugin_voters.go` (live voters per workspace; shadow excludes them)
- **Modify:** `cmd/harness-router/plugin_command.go` (`promote`, `demote`, `list`)
- **Create:** `cmd/harness-router/live_voter_test.go`

## Steps
1. Write the failing tests.
2. Writes go to a temp file renamed in the same directory, mode 0600, under an exclusive `flock` on `rollout.json.lock`.

## Success Criteria
- [ ] Rollout, router and `cmd` tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^(TestLiveVoter|TestPromoteNeedsVerify|TestLiveNeedsSameIdentity|TestLiveVerdictChecked)' ./cmd/harness-router ./internal/kernel/rollout) && grep -q -- '--- PASS: TestLiveVoterOneWorkspaceOnly' <<<"$out" && grep -q -- '--- PASS: TestPromoteNeedsVerify' <<<"$out" && grep -q -- '--- PASS: TestLiveNeedsSameIdentity' <<<"$out" && grep -q -- '--- PASS: TestLiveVoterNeverPrivate' <<<"$out" && make test`

## Risks
- "After the decision models" means a live plugin rarely decides → it is the safe default; the order, the budget split and relocking are open decisions.
