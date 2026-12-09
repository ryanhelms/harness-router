---
phase: 9
title: "add-plugin-verify"
status: pending
priority: P1
effort: "1d"
depends_on: [7, 8]
---

# Phase 9: Add `plugin verify` and verify receipts

## Overview
`harness-router plugin verify <id> [--fixture FILE]` runs Phase 8's evaluation and applies the gate that `eval-router`'s live calibration uses:
- zero private-policy violations;
- zero false local offloads;
- accuracy and schema validity at or above the thresholds.

The gate must hold on cases the plugin did not write (calibration or a user fixture) as well as on its own. A run with only the plugin's own sets never passes.

The receipt goes to `<home>/plugins/receipts/<id>.json` (mode 0600). That is beside the other trust records and outside the plugin's own `Dir()`. It holds:
- the plugin identity: ID, version, and the pin once D2 adds one;
- the set digests and which kinds of case ran;
- the scores, pass or fail, and the time.

`plugin verify` also prints Phase 7's shadow agreement. `eval-router --plugin <id>` adds the plugin voter beside the configured decision models. This phase adds the `plugin` command group.

## Tests (write first)
- [ ] `TestPluginVerifyWritesReceipt`: a fake voter that answers every case passes; the receipt holds identity, digests, case kinds and scores.
- [ ] `TestPluginVerifyFailsGate`: one false local offload fails the gate.
- [ ] `TestPluginVerifyOwnSetsOnlyFails`: with no calibration rule and no fixture, the receipt says fail.
- [ ] `TestPluginVerifyNeedsSetup`: an unverified setup is refused, as for `eval-router`.

## Files
- **Create:** `cmd/harness-router/plugin_command.go` (the `plugin` group; `verify`)
- **Create:** `cmd/harness-router/plugin_command_test.go`
- **Modify:** `cmd/harness-router/evaluation.go` (`--plugin`)
- **Modify:** `cmd/harness-router/main.go` (dispatch `plugin`; help text)

## Steps
1. Write the failing tests.
2. Write the receipt to a temp file and rename it in the same directory.

## Success Criteria
- [ ] `cmd` tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestPluginVerify' ./cmd/harness-router) && grep -q -- '--- PASS: TestPluginVerifyWritesReceipt' <<<"$out" && grep -q -- '--- PASS: TestPluginVerifyFailsGate' <<<"$out" && grep -q -- '--- PASS: TestPluginVerifyOwnSetsOnlyFails' <<<"$out" && make test`

## Risks
- A plugin process could overwrite its own receipt → receipts live outside every plugin directory, and D3 Phase 4 confines a plugin's writes to a scratch directory.
