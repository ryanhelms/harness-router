---
phase: 4
title: "add-plugin-loader"
status: completed
priority: P1
effort: "1d"
depends_on: [1, 2]
---

# Phase 4: Add the plugin loader and per-plugin broker clients

## Overview
The loader turns the composition root's list of linked plugins into a resolved registry. It assigns tier, grants, locality and order; plugins never set them. Each plugin gets a `broker.Client` with its identity fixed, never the `*Broker`, so a plugin cannot forge a context frame to call as the kernel.

## Tests (write first)
- [ ] `TestInternalGrants`: internal plugins receive `prompt.read`, `prompt.private`, `workspace.read` and `LocalVerified`.
- [ ] A private plugin receives exactly the grants its loader entry lists. (C2 Phase 1 decides the images grants.)
- [ ] `TestConfiguredOrder`: order comes from `plugins.order`, then from list position; a plugin cannot pass its own order.
- [ ] `plugins.disabled` is passed to `Resolve`; disabling an internal plugin fails; the report lists contributions lost with a disabled owner.
- [ ] `TestClientFixedIdentity`: `Client.Call` and `Client.CallPlugin` always call as their plugin; with a context carrying another plugin's frame, they return `ErrCaller`.
- [ ] `Client` exposes no way to reach the `*Broker` or the registry.

## Files
- **Create:** `internal/kernel/loader/loader.go` (`Entry{ID, Tier, Grants, Locality, Requires, Dir, Register func(*Registrar) error}`, `Load(entries, config.Plugins) (*Loaded, error)`)
- **Create:** `internal/kernel/loader/loader_test.go`
- **Create:** `internal/kernel/broker/client.go` (`Broker.For(plugin) *Client`, `Client.Call`, `Client.CallPlugin`)
- **Create:** `internal/kernel/broker/client_test.go`

## Steps
1. Write the failing tests.
2. `Registrar` wraps `slots.Declare` and `Contribute` for one plugin and fills in `order` from configuration. It has no order argument.
3. `Loaded` holds the registry, broker, per-plugin clients and the disabled report for `doctor`.

## Success Criteria
- [ ] Loader and broker tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/kernel/loader ./internal/kernel/broker) && grep -q -- '--- PASS: TestInternalGrants' <<<"$out" && grep -q -- '--- PASS: TestClientFixedIdentity' <<<"$out" && make test`

## Risks
- A loader entry that grants `LocalVerified` is an assertion, not a check → only `cmd` builds entries; Plan D replaces the assertion with sandbox verification.
