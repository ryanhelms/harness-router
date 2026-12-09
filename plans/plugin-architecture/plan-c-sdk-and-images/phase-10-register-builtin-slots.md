---
phase: 10
title: "register-builtin-slots"
status: pending
priority: P1
effort: "1d"
depends_on: [5]
---

# Phase 10: Declare kernel slots and register built-ins

## Overview
Declare every kernel slot from the design table with its openness and minimum tier, so the loader refuses wrong contributions with clear errors. Route two of them through the registry now:
- **`kernel.generate` (Extend):** the text and image executors become contributions, and the capability registry is built from them.
- **`kernel.config.backend` (Replace):** the file backend is its one provider.

`kernel.operation` and `kernel.ui.panel` are declared here and wired in Phases 19–20. The other slots are declared only (see Out of Scope).

## Tests (write first)
- [ ] The slot table matches the design: sealed slots refuse a private contribution; `kernel.config.backend` refuses a second provider.
- [ ] `dispatchNative` finds text and image executors through `kernel.generate` contributions, and Phase 1 tests pass.
- [ ] An executor returns a `NativeResult` value; the kernel writes the reply.
- [ ] Startup with no `kernel.config.backend` provider, or a provider whose reply has an error, fails closed. The caller checks `len(replies)` and `replies[0].Err`.
- [ ] Two `kernel.generate` contributions for one capability fail at load.

## Files
- **Create:** `internal/kernel/kernelslots/table.go` (IDs, `SlotSpec`s, `Declare` for all)
- **Create:** `internal/kernel/kernelslots/table_test.go`
- **Modify:** `internal/ingress/native.go` (`newCapabilities` fills from slot contributions; executors return `NativeResult`)
- **Create:** `cmd/harness-router/plugins.go` (composition root: kernel entries, loader call, store backend from the slot)
- **Modify:** `cmd/harness-router/main.go` (build the loader before `ingress.New`)

## Steps
1. Write the failing tests.
2. `kernel.generate` is declared `slots.Declare[broker.Handler]`, and the kernel calls it through the broker as `kernel`, so labels and grants apply to every generator. The text and image executors in `native.go` are wrapped as Handlers that take a kernel request struct (`generateRequest{Method, Turn, Req, Config, Decision}`); Phase 16 converts that struct to SDK data types for SDK plugins. `kernel.config.backend` is a Replace slot of `config.Backend` values, read once at startup.
3. Read `plugins:` with `config.PluginSettings` from the backend before the full decode, then resolve, then decode.
4. Changing `plugins:` while the daemon runs is logged as "restart required" by the watcher; nothing reloads.

## Success Criteria
- [ ] Kernel, ingress and CLI tests pass; the daemon starts on an existing `config.yaml`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/kernel/... ./internal/ingress ./cmd/harness-router && make test`

## Risks
- Startup order changes (plugins before config) → an acceptance test starts the daemon on a fresh home and on an existing home.
