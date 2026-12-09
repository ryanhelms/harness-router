---
phase: 1
title: "add-sandbox-verification"
status: pending
priority: P1
effort: "1d"
depends_on: []  # D2 Phase 6 (the launcher)
---

# Phase 1: Verify the sandbox with a probe

## Overview
`sandbox.Verify(ctx, spec) (Verification, error)` launches `<router> __sandbox-probe` through `Command` with the same profile bytes and limits as the target. The kernel first opens these listeners:
- TCP on 127.0.0.1 and on ::1 (where IPv6 exists);
- a UDP socket on 127.0.0.1;
- a Unix socket in a fresh 0700 temp directory.

The probe tries each one and reports on stdout. Verification passes only if every attempt failed, no listener accepted a connection or received a datagram within the timeout, and the probe exited 0.

A `Verification` has unexported fields: the backend, the shim's resolved path, the SHA-256 of the profile bytes and the limits. Only `Verify` makes a passing one. `Command` takes an optional `Verification` and refuses one that does not match its spec. Results are cached per daemon for each profile digest.

`main` dispatches `__sandbox-exec` and `__sandbox-probe` before anything else. Neither is in the help text.

## Tests (write first)
- [ ] `TestVerifyDeniesNetwork`: passes on Linux and macOS.
- [ ] `TestVerifyFailsOpenProfile`: a test-only spec that skips the deny makes `Verify` fail, and the listener sees the connection.
- [ ] `TestVerificationBoundToProfile`: a `Verification` for profile A refuses a `Command` for profile B.
- [ ] `TestVerifyUnavailable`: where `Command` is unavailable, `Verify` fails with `ErrUnavailable`.
- [ ] A zero `Verification{}` is never accepted.

## Files
- **Create:** `internal/kernel/sandbox/verify.go`
- **Create:** `internal/kernel/sandbox/probe.go`
- **Create:** `internal/kernel/sandbox/verify_test.go`
- **Modify:** `cmd/harness-router/main.go` (`sandbox.MaybeRunShim()` first)

## Steps
1. Write the failing tests.
2. The probe binary is the router itself, so the probe tests the same launch path a plugin gets.

## Success Criteria
- [ ] Verification tests pass on Linux and macOS.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestVerif' ./internal/kernel/sandbox) && grep -q -- '--- PASS: TestVerifyDeniesNetwork' <<<"$out" && grep -q -- '--- PASS: TestVerifyFailsOpenProfile' <<<"$out" && grep -q -- '--- PASS: TestVerificationBoundToProfile' <<<"$out" && make test`

## Risks
- The probe passes but a plugin uses a path it did not try → the filter denies `socket(2)` itself, and the probe includes a Unix socket; new paths add probe cases, never exceptions.
