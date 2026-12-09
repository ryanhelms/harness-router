---
phase: 10
title: "prove-third-party-voter"
status: pending
priority: P1
effort: "1d"
depends_on: [6]  # also D1 Phase 11 and D2 Phase 10
---

# Phase 10: Prove the roadmap exit end to end

## Overview
One end-to-end test in `cmd` walks the roadmap's exit. It launches from a router binary copied under the test's router home (`<home>/bin/<target>/<sha>/harness-router`), as a real install has it:
1. Pack and install the example keyword voter (manifest `local-verified`) with its pin, and grant `prompt.read`.
2. The daemon loads it confined and `LocalVerified`, in shadow mode. Ordinary turns record shadow votes; decisions do not change.
3. `plugin verify --fixture` passes on the example's sets and a user fixture.
4. `plugin promote --workspace A`: its verdict acts in A and its subdirectories only; B is unchanged.
5. Private and local-only turns in A send it no frame (the process host's per-plugin frame counter stays at 0).
6. `plugin install --upgrade` to a new pin returns it to shadow in A.
7. Crashing it three times quarantines it; routing matches the uninstalled case.

The test must not skip on `ubuntu-latest` or `macos-latest`. Where `Verify` is unavailable, it asserts that the plugin loads as `network` and still never sees a private turn.

## Tests (write first)
- [ ] `TestThirdPartyVoterExit`: steps 1–7.

## Files
- **Create:** `cmd/harness-router/third_party_voter_test.go`

## Steps
1. Write the test; fix only what it finds, in the phases it exercises.
2. When it passes on `develop`, mark Plan D's exit items in `../roadmap.md` (TypeScript and Python wait for D4).

## Success Criteria
- [ ] The test passes on `ubuntu-latest` and `macos-latest` through `make test-sandbox`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestThirdPartyVoterExit$' ./cmd/harness-router) && grep -q -- '--- PASS: TestThirdPartyVoterExit' <<<"$out" && ! grep -q -- '--- SKIP: TestThirdPartyVoterExit' <<<"$out" && make test`

## Risks
- The test is slow (build, pack, start a process) → `TestMain` builds the example once per package run, with `GOWORK=off CGO_ENABLED=0 go build -mod=readonly`.
