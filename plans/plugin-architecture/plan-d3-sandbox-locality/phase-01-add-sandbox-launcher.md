---
phase: 1
title: "add-sandbox-launcher"
status: completed
priority: P1
effort: "2d"
depends_on: []
---

# Phase 1: Add the sandbox launcher, its filters and its limits

## Overview
`sandbox.Command(spec Spec) (*exec.Cmd, error)` builds the one command shape every sandboxed process uses. `Spec` holds:
- `Argv`, `Dir` and `Env`;
- `Files`: read paths, write paths and executable paths (Phase 2 and Phase 4 fill them);
- `DenyNetwork`: true for a local claim; false leaves IPv4 and IPv6 sockets open;
- `Limits`: CPU seconds, open files, file size and (Linux only) address space; core dumps are always 0;
- `ExtraFiles`: regular files only, such as images' GPU lease lock.

**Order: shim first, profile second.** The command runs the router binary as `__sandbox-exec`. The shim runs outside any profile: it locks its OS thread, refuses any inherited descriptor above 2 that is a socket, and applies the platform rules. It sets the limits last, just before `syscall.Exec`, so they cannot break the shim. On macOS it then `exec`s `/usr/bin/sandbox-exec -p <profile> <target>`, so no profile has to allow the shim. Every profile still allows the exact resolved router binary (read and execute, as a `literal`), so Phase 5's probe, which is the router binary, runs under the same profile bytes as the target. On a real install that binary is `<home>/bin/<target>/<sha>/harness-router`.

**darwin profile: deny by default.** The kernel composes the whole profile from these parts, joined with `"\n"`:
- `(version 1)(deny default)`;
- `(allow process-fork)`, and `process-exec` only for the resolved target, interpreter and router binary;
- reads and writes from `Files` only, plus a fixed system list: `literal "/"` (dyld) and the subpaths `/System/Library`, `/System/Volumes/Preboot/Cryptexes`, `/usr/lib`, `/usr/share`, `/usr/bin`, `/usr/sbin`, `/bin`, `/sbin`, `/private/etc`, `/Library/Apple`, `/dev/fd`, `/dev/null`, `/dev/zero`, `/dev/random` and `/dev/urandom`. Nothing under `/Users`, `$HOME` or `/private/var` is listed except the plugin's own scratch directory. (`internal/sessions/confinement.go` uses the same system list but also allows home-directory files for its CLIs; this composer copies only the system list.)
- a short, fixed `mach-lookup` allow list, found by starting a minimal Node and Python process under the profile; it never names `com.apple.nsurlsessiond` or `com.apple.coreservices.launchservicesd`;
- explicit `(deny lsopen)`, `(deny appleevent-send)` and `(deny signal (target others))`;
- `(allow network-outbound (remote ip))` only when `DenyNetwork` is false.

So LaunchServices (`open`), `launchctl`, AppleEvents and every unlisted mach service stay closed.

**linux (amd64, arm64): a seccomp filter on every sandboxed process.** `PR_SET_NO_NEW_PRIVS`, then a BPF filter with `SECCOMP_FILTER_FLAG_TSYNC`. It reads the fixed offsets: nr at 0, arch at 4, args at 16.
- Check `AUDIT_ARCH_X86_64` or `AUDIT_ARCH_AARCH64`, and kill on a mismatch. On amd64, refuse system call numbers with the x32 bit set.
- `socket`: `EPERM` for every family when `DenyNetwork`. Otherwise `EPERM` for every family except `AF_INET` and `AF_INET6`. `AF_UNIX` is always denied, which closes the D-Bus session bus (`systemd --user` transient units, the Secret Service).
- `EPERM` for `ptrace`, `process_vm_readv`, `process_vm_writev`, `pidfd_getfd` and `kcmp`.
- `ENOSYS` for `io_uring_setup`, `io_uring_enter` and `io_uring_register`.

**other systems and architectures:** `ErrUnavailable`. Windows is compile-only.

Default limits: 120 CPU seconds per process, 256 open files, 1 GiB file size, and on Linux 32 GiB of address space, which leaves room for V8 and wasm reservations.

## Tests (write first)
- [ ] `TestShimDeniesSocket` (linux): under the filter with `DenyNetwork`, `socket(AF_INET)`, `socket(AF_UNIX)` and `io_uring_setup` fail; `socketpair` and pipes work. Without `DenyNetwork`, `AF_INET` works and `AF_UNIX` still fails.
- [ ] `TestShimDeniesProcessAccess` (linux): `ptrace`, `process_vm_readv` and `pidfd_getfd` fail.
- [ ] `TestDarwinDenyByDefault` (darwin): a child cannot exec `/usr/bin/open` or `/bin/launchctl`, cannot read a file outside `Files`, and cannot signal its parent.
- [ ] `TestShimRefusesSocketFD`: an inherited socket descriptor makes the shim exit non-zero before `exec`.
- [ ] `TestLimits`: a child that spins past its CPU limit is killed; a minimal Node and Python start succeeds under the default address-space limit (linux).
- [ ] `TestProfileComment`: a `Files` path containing `;` cannot comment out a later rule (paths are quoted, parts joined with `"\n"`).

## Files
- **Create:** `internal/kernel/sandbox/sandbox.go` (`Spec`, `Command`, `MaybeRunShim`, limits)
- **Create:** `internal/kernel/sandbox/profile_darwin.go`
- **Create:** `internal/kernel/sandbox/seccomp_linux.go`
- **Create:** `internal/kernel/sandbox/sandbox_other.go`
- **Create:** `internal/kernel/sandbox/sandbox_test.go` (`TestMain` calls `MaybeRunShim` first)

## Steps
1. Write the failing tests.
2. Build the BPF program from `golang.org/x/sys/unix` only (`SockFilter`, `SockFprog`, `SYS_SECCOMP`); add no module and do not bump `x/sys`.
3. Cross-compile all six release targets with `CGO_ENABLED=0`.

## Success Criteria
- [ ] Sandbox tests pass on Linux and macOS; the package builds for all six targets.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && for t in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64 windows/arm64 windows/amd64; do GOOS=${t%/*} GOARCH=${t#*/} CGO_ENABLED=0 GOWORK=off go build -mod=readonly ./internal/kernel/sandbox || exit 1; done && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/kernel/sandbox) && grep -Eq -- '--- PASS: Test(ShimDeniesSocket|DarwinDenyByDefault)' <<<"$out" && grep -q -- '--- PASS: TestShimRefusesSocketFD' <<<"$out" && grep -q -- '--- PASS: TestProfileComment' <<<"$out" && make test`

## Risks
- A missed system call opens a path out → Phase 5's probe tests outcomes, not the filter, on every start.
- `RLIMIT_AS` is not enforced on macOS → the darwin limits are CPU, files and file size; `doctor` says so.
- The mach allow list is too short for a runtime → the Node and Python start tests find it; it is never widened for one plugin.
