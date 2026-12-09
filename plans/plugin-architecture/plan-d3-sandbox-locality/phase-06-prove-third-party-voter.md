---
phase: 6
title: "prove-third-party-voter"
status: pending
priority: P1
effort: "1d"
depends_on: [2]  # also D1 Phase 8 and D2 Phase 11
---

# Phase 6: Prove the Plan D exit with a sandboxed third-party voter

## Overview
One end-to-end test in `cmd` walks the roadmap's exit, using the real binary paths:
1. Pack and install the example keyword voter (manifest `local-verified`) with its pin, and grant `prompt.read`.
2. The daemon loads it sandboxed and `LocalVerified`, in shadow mode. Ordinary turns record shadow votes; decisions do not change.
3. `plugin verify` passes on the example's evaluation sets.
4. `plugin promote --workspace A`: its verdict acts in A only; B is unchanged.
5. Private and local-only turns in A send it no frame (the process host's per-plugin frame counter stays at 0).
6. Crashing it three times quarantines it; routing matches the uninstalled case.

On Linux CI and macOS the test must not skip. Where `Verify` is unavailable it asserts the plugin loads as `network` and still never sees a private turn.

## Tests (write first)
- [ ] `TestThirdPartyVoterExit`: steps 1–6.

## Files
- **Create:** `cmd/harness-router/third_party_voter_test.go`
- **Create:** `sdk/examples/go/keyword-voter/plugin.json`
- **Create:** `sdk/examples/go/keyword-voter/eval/rules.jsonl`

## Steps
1. Write the test; fix only what it finds in the phases it exercises.
2. When it passes on `develop`, mark Plan D's exit items in `../roadmap.md` (TypeScript and Python wait for D4).

## Success Criteria
- [ ] The test passes on `ubuntu-latest` and `macos-latest`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestThirdPartyVoterExit$' ./cmd/harness-router) && grep -q -- '--- PASS: TestThirdPartyVoterExit' <<<"$out" && ! grep -q -- '--- SKIP: TestThirdPartyVoterExit' <<<"$out" && make test`

## Risks
- The test is slow (build, pack, start a process) → it builds the example once per package run in `TestMain`.
