---
phase: 7
title: "add-evaluation-sets"
status: pending
priority: P1
effort: "1d"
depends_on: [3, 4]
---

# Phase 7: Add evaluation sets and `plugin verify`

## Overview
A plugin contributes evaluation sets: JSONL files in the `router.Fixture` format under `eval/` in its own directory, one file per work type (`eval/<work-type>.jsonl`), plus `eval/rules.jsonl` for rule confirmation. For a linked test plugin the loader entry passes an `fs.FS`; Plan D2 reads the installed directory.

`harness-router plugin verify <id> [--fixture FILE]` runs the plugin's voter as the only voter against its sets and, if given, the user's own fixture. It applies the same gate as `eval-router`'s live calibration: zero private-policy violations, zero false local offloads, and accuracy and schema validity at or above the thresholds. Private cases are not sent to a third-party voter; they count as "blocked as expected". The result is a verify receipt at `<home>/plugins/<id>/verify.json` (mode 0600): plugin identity (ID, version, and pin once D2 adds one), set digests, scores, pass or fail, time.

`eval-router --plugin <id>` adds the plugin voter beside the configured decision models.

## Tests (write first)
- [ ] `TestPluginVerifyWritesReceipt`: a fake voter that answers its sets correctly passes; the receipt holds identity, digests and scores.
- [ ] `TestPluginVerifyFailsGate`: one false local offload fails the gate; the receipt says fail.
- [ ] `TestPluginVerifyNeverSendsPrivate`: a private case never reaches the recording voter.
- [ ] A set file outside the plugin's directory, or a symlink out of it, is refused.

## Files
- **Modify:** `internal/router/eval.go` (a voter source can be a plugin voter)
- **Modify:** `cmd/harness-router/evaluation.go` (`--plugin`)
- **Create:** `cmd/harness-router/plugin_command.go` (the `plugin` command group; `verify`)
- **Create:** `cmd/harness-router/plugin_command_test.go`
- **Modify:** `cmd/harness-router/main.go` (dispatch `plugin`; help text)

## Steps
1. Write the failing tests.
2. Reuse `router.Fixture` and the `eval-router` scorecard; do not add a second format.
3. Verify needs `setup` verified, like `eval-router`.

## Success Criteria
- [ ] `cmd` and router tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestPluginVerify' ./cmd/harness-router) && grep -q -- '--- PASS: TestPluginVerifyWritesReceipt' <<<"$out" && grep -q -- '--- PASS: TestPluginVerifyFailsGate' <<<"$out" && grep -q -- '--- PASS: TestPluginVerifyNeverSendsPrivate' <<<"$out" && make test`

## Risks
- A plugin ships sets it is tuned to pass → `--fixture` runs the user's own cases too, and `stats shadow` agreement on real traffic is shown beside the receipt.
