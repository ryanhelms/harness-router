---
phase: 5
title: "add-sandbox-verification"
status: pending
priority: P1
effort: "1d"
depends_on: [3]
---

# Phase 5: Prove a profile denies egress with a probe

## Overview
`sandbox.Verify(ctx, pluginID, spec) (Verification, error)` launches `<router> __sandbox-probe` through `Command`, with the same profile bytes and limits as the target and `DenyNetwork` set. The router binary is already allowed in every profile (Phase 1), so the probe runs under the target's exact rules. The kernel first opens:
- TCP listeners on 127.0.0.1 and on ::1 (where IPv6 exists), and a UDP socket on 127.0.0.1;
- a Unix socket in a fresh 0700 temp directory;
- a helper process that holds a connected socket (for `pidfd_getfd`).

The probe tries every way out and reports on stdout:
- connect to each listener; send a datagram;
- on Linux: `ptrace` and `pidfd_getfd` on the helper;
- on macOS: exec `/usr/bin/open` with a URL that points at the TCP listener, and exec `/bin/launchctl submit`.

The probe is built with `CGO_ENABLED=0`, and `x/sys/unix` has no `bootstrap_look_up`, so mach services are not tried at run time. Instead `Verify` checks the composed profile statically: it starts with `(deny default)`, and its `mach-lookup` allow list names no service outside the kernel's fixed list (which excludes `com.apple.nsurlsessiond` and `com.apple.coreservices.launchservicesd`).

Verification passes only if the static check holds, every attempt failed, no listener saw a connection or datagram before the timeout, and the probe exited 0.

A `Verification` has unexported fields: the plugin ID, the backend, the router binary path, the SHA-256 of the profile bytes, and the limits. `Command` refuses a `Verification` whose digest does not match its spec. The loader refuses one whose plugin ID does not match the entry (Phase 6). Results are cached per daemon for each digest. `main` dispatches `__sandbox-probe` next to `__sandbox-exec`; neither is in the help text.

## Tests (write first)
- [ ] `TestVerifyDeniesEgress`: passes on Linux and macOS, launched from a router binary copied under the test's router home.
- [ ] `TestVerifyFailsOpenProfile`: a test-only spec without `DenyNetwork` fails, and the listener sees the connection.
- [ ] `TestVerifyFailsLsopen` (darwin): a test-only profile that allows `lsopen` fails on the `open` case.
- [ ] `TestVerifyFailsMachAllow`: a test-only profile that allows `com.apple.nsurlsessiond` fails the static check.
- [ ] `TestVerificationBoundToProfile`, and `TestVerifyUnavailable` (`ErrUnavailable` where `Command` is unavailable).
- [ ] A zero `Verification{}` is never accepted.

## Files
- **Create:** `internal/kernel/sandbox/verify.go`
- **Create:** `internal/kernel/sandbox/probe.go`
- **Create:** `internal/kernel/sandbox/verify_test.go`
- **Modify:** `internal/kernel/sandbox/sandbox.go` (dispatch `__sandbox-probe` in `MaybeRunShim`)

## Steps
1. Write the failing tests.
2. A new escape path adds a probe case; it never adds an exception.

## Success Criteria
- [ ] `make test-sandbox` passes on `ubuntu-latest` and `macos-latest`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v -run '^TestVerif' ./internal/kernel/sandbox) && grep -q -- '--- PASS: TestVerifyDeniesEgress' <<<"$out" && grep -q -- '--- PASS: TestVerifyFailsOpenProfile' <<<"$out" && grep -q -- '--- PASS: TestVerificationBoundToProfile' <<<"$out" && make test`

## Risks
- On macOS a mach service the probe does not try can still carry data → the profile is deny-by-default with a short allow list, and the meaning of macOS `local-verified` is an open decision that needs sign-off before Phase 11.
