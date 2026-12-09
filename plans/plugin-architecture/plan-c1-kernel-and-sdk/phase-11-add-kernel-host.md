---
phase: 11
title: "add-kernel-host"
status: completed
priority: P1
effort: "1d"
depends_on: [4, 9]
---

# Phase 11: Add the kernel host for SDK plugins

## Overview
Adapt `sdk/go` to the kernel:
- an SDK `Registrar` over the loader's `Registrar`;
- slot declarations as `slots.Declare[broker.Handler]`, with the generated `Validate()` as the slot `Validator`;
- a scoped `Host`.

Convert `ir.Request`, `router.Decision`, `telemetry.Event`, `config.WorkType` and the kernel `generateRequest` into SDK data types here, so plugin code uses only SDK types and kernel types can change freely. `Host.State()` is an encrypted store under the plugin's own directory.

## Tests (write first)
- [ ] An SDK plugin's `DeclareSlot` becomes a kernel slot owned by its ID; a slot ID without its prefix is refused.
- [ ] `TestSDKGeneratorInKernelSlot`: an SDK `generate.v1` contribution becomes a `broker.Handler` in `kernel.generate`, beside the kernel's own, and is selected through `capability.Registry` by its `describe().capability`.
- [ ] A reply that fails `Validate()` reaches the owner as `ErrReplyInvalid`.
- [ ] `Host.Broker()` is the plugin's `broker.Client`; it calls only as that plugin.
- [ ] `TestStateEncrypted`: `State()` files are mode 0600 in a 0700 directory, encrypted with AES-GCM under a 32-byte key created the way `internal/sessions/ledger.go` creates its key. Tampered data fails to read.
- [ ] `Dir()` is `<home>/plugins/<id>`, unless the loader entry names a legacy directory (C2: images uses `<home>/media`).
- [ ] Converting a private request carries the `private` label; a converted request never holds the raw body.
- [ ] `TestLabelTableParity`: the same label table test runs against the kernel broker and the `testkit` broker, with the same answers.

## Files
- **Create:** `internal/kernel/host/host.go` (SDK `Registrar` and `Host`)
- **Create:** `internal/kernel/host/convert.go`
- **Create:** `internal/kernel/host/state.go`
- **Create:** `internal/kernel/host/host_test.go`
- **Create:** `internal/kernel/host/state_test.go`

## Steps
1. Write the failing tests.
2. Copy the key-file pattern from `sessions.privateKey`. Do not import `sessions`, which is a future private plugin.
3. The host never exposes the `*Broker`, the registry, `config.Store` or the router token.

## Success Criteria
- [ ] Host tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/kernel/host) && grep -q -- '--- PASS: TestSDKGeneratorInKernelSlot' <<<"$out" && grep -q -- '--- PASS: TestStateEncrypted' <<<"$out" && grep -q -- '--- PASS: TestLabelTableParity' <<<"$out" && make test`

## Risks
- Validating every reply costs latency → in-process validation is field checks only; the broker benchmark adds a validated case.
