---
phase: 9
title: "add-sdk-go-runtime"
status: completed
priority: P1
effort: "1d"
depends_on: [8]
---

# Phase 9: Add the hand-written Go runtime

## Overview
Write the plugin-facing API by hand: `Plugin`, `Registrar`, typed slots, `Host`, and typed adapters that turn a contract implementation into one untyped handler. Plugins never see order, tier, grants or locality; the loader supplies them. Stdlib only; no import of the router module.

## Tests (write first)
- [ ] `TestTypedSlot`: `DeclareSlot(SlotSpec[imageworkerv1.Worker]{ID: "images.worker", Openness: Extend, MinTier: ThirdParty, Labels: {Prompt}})` returns a handle; `Contribute(handle, impl)` accepts only that type (compile-time check through generics).
- [ ] `Registrar` has no method or field that takes an order, tier, grant or locality.
- [ ] `TestAdapterValidates`: the adapter decodes the method envelope, calls the implementation, runs `Validate()` on the request before the call and on the reply after it, and maps a failure to `ErrInvalidRequest` or `ErrInvalidReply`.
- [ ] `Host` has `Config()`, `Broker()` (a client fixed to this plugin), `Record(event)`, `Workspace(cwd)`, `State()` and `Dir()`. It returns no path outside the plugin's own directory.
- [ ] `State()` is a key-value interface: `Get`, `Put`, `Delete`; keys up to 128 bytes of `[a-z0-9._-]`, values up to 1 MiB.

## Files
- **Create:** `sdk/go/plugin.go` (`Plugin`, `Registrar`, `SlotSpec[T]`, `Slot[T]`)
- **Create:** `sdk/go/host.go` (`Host`, `Broker`, `State`, `Recorder`, `Workspace`)
- **Create:** `sdk/go/adapt.go` (typed contract → `Handler func(ctx, Envelope) (any, error)`)
- **Create:** `sdk/go/plugin_test.go`
- **Create:** `sdk/go/adapt_test.go`

## Steps
1. Write the failing tests.
2. Define `Envelope{Method string; Params json.RawMessage}`, so the same adapter serves in-process now and stdio in Plan D.
3. In process, the adapter passes generated Go values without a JSON round trip, but still calls `Validate()`.
4. `Dir()` deviates from the design's "never a path into the router home": it is the plugin's own directory under the home. Recorded in `decisions.md`.

## Success Criteria
- [ ] `sdk/go` tests pass with `-race`; `go vet` is clean.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(cd sdk/go && GOWORK=off go vet -mod=readonly ./... && GOWORK=off go test -mod=readonly -race -count=1 -v ./...) && grep -q -- '--- PASS: TestTypedSlot' <<<"$out" && grep -q -- '--- PASS: TestAdapterValidates' <<<"$out" && make test`

## Risks
- The API is hard to change after `v0.1.0` → C2 tags only after images uses every method, and after an explicit API review.
