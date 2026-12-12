---
phase: 3
title: "add-voter-host-adapter"
status: completed
priority: P1
effort: "4h"
depends_on: [1, 2]
---

# Phase 3: Call `voter.v1` contributions from the kernel

## Overview
Add the kernel side of `voter.v1` in `internal/kernel/host`: build `confirm_rule` and `score_work_types` envelopes from the router's inputs, attach the labels, and call one named contributor through the kernel's `broker.Client` with `CallPlugin`. Labels:
- `prompt` on every call;
- `private` when the turn is private **or local-only** (the work-type metadata matched the `secret` pattern in `internal/router/worktype.go`).

So a local-only call to a third-party voter fails at the broker (Phase 1), even if a caller forgets to skip it. The adapter returns the validated reply as router types; it applies no routing rules.

## Tests (write first)
- [ ] `TestVoterEnvelopeLabels`: `prompt` always; `private` for a private turn; `private` for a non-private call marked local-only.
- [ ] `TestVoterCallsOnlyNamedPlugin`: two voter contributions; a call reaches only the named one.
- [ ] `TestVoterLocalOnlyDeniedToThirdParty`: a local-only call to a third-party voter returns `ErrLabelDenied` and the handler never runs.
- [ ] An invalid reply (confidence 1.5, unknown work-type key) reaches the caller as `ErrReplyInvalid`.
- [ ] `ListVoters` returns each contribution's plugin ID and tier, in loader order.

## Files
- **Create:** `internal/kernel/host/voter.go` (`VoterEnvelope`, `CallVoter`, `ListVoters`)
- **Create:** `internal/kernel/host/voter_test.go`

## Steps
1. Write the failing tests.
2. Take the local-only flag as an input; do not copy the `secret` pattern. The router computes it (Phase 4 exports the check; Phase 5 passes it).
3. Never put the request or reply in a span or log.

## Success Criteria
- [ ] Host tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestVoter' ./internal/kernel/host) && grep -q -- '--- PASS: TestVoterEnvelopeLabels' <<<"$out" && grep -q -- '--- PASS: TestVoterLocalOnlyDeniedToThirdParty' <<<"$out" && make test`

## Risks
- Local-only drifts between router and host → the flag has one source, the router; Phase 5's test uses a credential-looking work-type example end to end.
