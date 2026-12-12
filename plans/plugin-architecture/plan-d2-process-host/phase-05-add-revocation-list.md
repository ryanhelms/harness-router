---
phase: 5
title: "add-revocation-list"
status: completed
priority: P1
effort: "4h"
depends_on: []
---

# Phase 5: Ship a revocation list in every release

## Overview
Each router release embeds `internal/kernel/revocation/revoked.json` with `go:embed`:
- `schema`: the format version.
- `pins`: SHA-256 pins with a reason and a date.
- `keys`: empty, reserved for the release key once it exists.

`revocation.Check(pin)` returns `ErrRevoked` with the reason. Install (Phase 7) and load (Phase 8) both call it. A new revocation needs a router release; there is no network fetch.

Tests in other packages replace the list through `revocation.SetForTest(list)`, which returns an error unless `testing.Testing()` is true. `TestRevocationListValid` runs in `make test` (CI) and, through `make check-release`, in the release workflow, so a bad list blocks a release. No separate release checklist is needed.

## Tests (write first)
- [ ] `TestRevokedPinRefused`: a listed pin returns `ErrRevoked` and its reason.
- [ ] `TestRevocationListValid`: the embedded file parses strictly; every pin is 64 lowercase hex characters; there are no duplicates; `keys` is an array.
- [ ] An unlisted pin passes.

## Files
- **Create:** `internal/kernel/revocation/revocation.go`
- **Create:** `internal/kernel/revocation/revoked.json` (`{"schema":1,"pins":[],"keys":[]}`)
- **Create:** `internal/kernel/revocation/revocation_test.go`
- **Modify:** `Makefile` (`check-release` also runs `TestRevocationListValid`)

## Steps
1. Write the failing tests.
2. `TestSetForTestOnlyInTests`: a source test checks that only `_test.go` files call `SetForTest`.

## Success Criteria
- [ ] Revocation tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/kernel/revocation) && grep -q -- '--- PASS: TestRevokedPinRefused' <<<"$out" && grep -q -- '--- PASS: TestRevocationListValid' <<<"$out" && make test`

## Risks
- A revoked plugin keeps running on old router builds → the list only protects current releases; `doctor` says so.
