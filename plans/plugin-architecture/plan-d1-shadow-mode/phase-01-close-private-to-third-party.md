---
phase: 1
title: "close-private-to-third-party"
status: completed
priority: P1
effort: "4h"
depends_on: []
---

# Phase 1: Close private data to the third-party tier

## Overview
Today `holds()` in `internal/kernel/broker/labels.go` gives the `private` label to any plugin with `prompt.private` and `LocalVerified`. The loader stops a third-party entry from claiming `LocalVerified`, but Plan D3 adds sandbox verification, which can make one. Close the door before then, with two independent gates:
- the loader refuses `prompt.private` in a third-party entry's grants;
- the broker refuses the `private` label to a third-party contributor or caller, whatever its grants and locality.

After this phase, `LocalVerified` matters for private-tier plugins (images' workers, D3) and is informational for third-party plugins.

## Tests (write first)
- [ ] `TestThirdPartyNeverPrivateBroker`: a third-party plugin added straight to the registry with every grant and `LocalVerified` gets `ErrLabelDenied` for a call that carries `private`, as contributor and as caller. Nothing reaches its handler.
- [ ] `TestThirdPartyNeverPrivateLoader`: `Load` refuses a third-party entry that lists `prompt.private`, with an error naming the plugin.
- [ ] A private-tier plugin with `prompt.private` and `LocalVerified` still receives `private` (no change for images).
- [ ] `TestLabelTableParity` still passes. If it uses a third-party plugin, it moves to the private tier; Phase 12 adds the tier to the shared table.

## Files
- **Modify:** `internal/kernel/broker/labels.go` (`holds` takes the tier)
- **Modify:** `internal/kernel/broker/broker.go` (pass `p.Tier` and `con.Tier` to `holdsAll`)
- **Modify:** `internal/kernel/broker/broker_test.go`
- **Modify:** `internal/kernel/loader/loader.go` (`checkEntries`)
- **Modify:** `internal/kernel/loader/loader_test.go`

## Steps
1. Write the failing tests.
2. Add the tier check to `holds` before the grant check. Keep the kernel exception.
3. Update the loader package comment: `LocalVerified` never opens private data to the third-party tier.

## Success Criteria
- [ ] Both gates fail closed on their own: each test bypasses the other gate.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestThirdPartyNeverPrivate' ./internal/kernel/broker ./internal/kernel/loader) && grep -q -- '--- PASS: TestThirdPartyNeverPrivateBroker' <<<"$out" && grep -q -- '--- PASS: TestThirdPartyNeverPrivateLoader' <<<"$out" && make test`

## Risks
- The broker benchmark regresses → one extra comparison; `make bench` before and after.
