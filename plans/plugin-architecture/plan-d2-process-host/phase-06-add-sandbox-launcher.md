---
phase: 6
title: "add-sandbox-launcher"
status: pending
priority: P1
effort: "2d"
depends_on: []
---

# Phase 6: Add the sandbox launcher and its limits

## Overview
`sandbox.Command(spec Spec) (*exec.Cmd, error)` builds the one command shape every sandboxed process uses. `Spec` holds:
- `Argv`, `Dir` and `Env`;
- `Profile`: macOS rules that come before the kernel's deny, such as images' `.sb` file;
- `Limits`: address space (Linux only), CPU seconds, open files, file size; core dumps are always 0;
- `ExtraFiles`: regular files only, such as images' GPU lease lock.

The command re-executes the router binary as `__sandbox-exec`. The shim locks its OS thread, sets the limits, refuses any inherited descriptor above 2 that is a socket, applies the platform deny, and calls `syscall.Exec`.
- **darwin:** the outer command is `/usr/bin/sandbox-exec -p <Profile + "(deny network*)">`, wrapping the shim. The deny is always the last rule, so it overrides any earlier `(allow network*)`.
- **linux (amd64, arm64):** `PR_SET_NO_NEW_PRIVS`, then a seccomp BPF filter installed with `SECCOMP_FILTER_FLAG_TSYNC`:
  - check `AUDIT_ARCH_X86_64` or `AUDIT_ARCH_AARCH64`, and kill on a mismatch;
  - on amd64, refuse system call numbers with the x32 bit set;
  - `socket` returns `EPERM`; `io_uring_setup`, `io_uring_enter` and `io_uring_register` return `ENOSYS`;
  - everything else is allowed.
- **other systems and architectures:** `ErrUnavailable`.

`sandbox.MaybeRunShim()` must run first in `main` and in `TestMain`.

## Tests (write first)
- [ ] `TestShimDeniesSocket` (linux): under the shim, a child's `socket(AF_INET)`, `socket(AF_UNIX)` and `io_uring_setup` all fail; `socketpair` and pipes work.
- [ ] `TestDarwinDenyIsLast` (darwin): a profile that ends in `(allow network*)` still cannot connect.
- [ ] `TestShimRefusesSocketFD`: an inherited socket descriptor makes the shim exit non-zero before `exec`.
- [ ] `TestLimits`: a child that spins past its CPU limit is killed; a child that allocates past its address-space limit fails (linux).
- [ ] Windows is compile-only: `sandbox_other.go` returns `ErrUnavailable` from `Command`, and the Verify cross-compiles both Windows targets. CI runs no Windows tests.

## Files
- **Create:** `internal/kernel/sandbox/sandbox.go` (`Spec`, `Command`, `MaybeRunShim`)
- **Create:** `internal/kernel/sandbox/sandbox_darwin.go`
- **Create:** `internal/kernel/sandbox/sandbox_linux.go` (filter, limits)
- **Create:** `internal/kernel/sandbox/sandbox_other.go`
- **Create:** `internal/kernel/sandbox/sandbox_test.go`

## Steps
1. Write the failing tests.
2. Build the BPF program from `golang.org/x/sys/unix` (`SockFilter`, `SockFprog`, `SYS_SECCOMP`) only; add no module and do not bump `x/sys`.
3. Cross-compile all six release targets with `CGO_ENABLED=0`.

## Success Criteria
- [ ] Sandbox tests pass on Linux and macOS; the package builds for all six targets.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && for t in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64 windows/arm64 windows/amd64; do GOOS=${t%/*} GOARCH=${t#*/} CGO_ENABLED=0 GOWORK=off go build -mod=readonly ./internal/kernel/sandbox || exit 1; done && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/kernel/sandbox) && grep -Eq -- '--- PASS: Test(ShimDeniesSocket|DarwinDenyIsLast)' <<<"$out" && grep -q -- '--- PASS: TestShimRefusesSocketFD' <<<"$out" && make test`

## Risks
- A missed system call opens a path to the network (for example a future socket-creating call) → D3 Phase 1's probe tests the outcome, not the filter, on every start.
- `RLIMIT_AS` is not enforced on macOS → the darwin limits are CPU, files and file size; `doctor` says so.
