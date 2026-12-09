---
phase: 5
title: "add-plugin-loader"
status: pending
priority: P1
effort: "1d"
depends_on: [2, 3]
---

# Phase 5: Add the plugin loader and per-plugin broker clients

## Overview
The loader turns the composition root's list of linked plugins into a resolved registry. It assigns tier, grants, locality and order; plugins never set them. Each plugin gets a `broker.Client` with its identity fixed, never the `*Broker`, so a plugin cannot forge a context frame to call as the kernel.

## Tests (write first)
- [ ] Internal plugins receive `prompt.read`, `prompt.private`, `workspace.read` and `LocalVerified`.
- [ ] A private plugin receives the grants its entry lists. For `images`, Phase 1's private-turn result sets them: if private image jobs queue today, it gets `prompt.read`, `prompt.private`, `workspace.read` and `LocalVerified`.
- [ ] Order comes from `plugins.order`, then from list position; a plugin cannot pass its own order.
- [ ] `plugins.disabled` is passed to `Resolve`; disabling an internal plugin fails; the report lists contributions lost with a disabled owner.
- [ ] `Client.Call` always calls as its plugin; with a context carrying another plugin's frame, it returns `ErrCaller`.
- [ ] `Client` exposes no way to reach the `*Broker` or the registry.

## Files
- **Create:** `internal/kernel/loader/loader.go` (`Entry{ID, Tier, Grants, Locality, Requires, Register func(*Registrar) error}`, `Load(entries, config.Plugins) (*Loaded, error)`)
- **Create:** `internal/kernel/loader/loader_test.go`
- **Create:** `internal/kernel/broker/client.go` (`Broker.For(plugin) *Client`, `Client.Call`)
- **Create:** `internal/kernel/broker/client_test.go`

## Steps
1. Write the failing tests.
2. `Registrar` wraps `slots.Declare` and `Contribute` for one plugin and fills in `order` from configuration. It has no order argument.
3. `Loaded` holds the registry, broker, per-plugin clients and the disabled report for `doctor`.

## Success Criteria
- [ ] Loader and broker tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/kernel/... && make test`

## Risks
- Granting `images` `LocalVerified` is an assertion, not a check → record it in `decisions.md`; Plan D replaces it with sandbox verification.
