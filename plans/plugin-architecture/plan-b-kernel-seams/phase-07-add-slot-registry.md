---
phase: 7
title: "add-slot-registry"
status: completed
priority: P1
effort: "1d"
depends_on: []
---

# Phase 7: Add the slot registry

## Overview
Add the registry that enforces slot ownership, openness, minimum tier and order. Nothing registers yet; Plan C wires built-ins.

## Tests
- [ ] `Sealed`: a private or third-party contribution is rejected.
- [ ] `Extend`: configured order, internal tier first; a tie fails at load.
- [ ] `Replace`: a second provider is rejected.
- [ ] Contribution to `x.slot` without `requires: x` is rejected; a requires-cycle is rejected.
- [ ] Slot IDs not prefixed by their owner (`kernel.` or `<plugin-id>.`) are rejected.
- [ ] Disabling an owner disables contributions to its slots and reports them.
- [ ] `Contribution` carries `Grants` and `Locality`, set by the loader, never by the plugin.

## Files
- **Create:** `internal/kernel/slots/spec.go` (`Tier`, `Openness`, `SlotSpec`, `Contribution` with `Grants`, `Locality`)
- **Create:** `internal/kernel/slots/registry.go`
- **Create:** `internal/kernel/slots/registry_test.go`

## Steps
1. Write the failing tests above.
2. Implement the registry with `Get[T](r, id) []T` in resolved order.
3. Tier, grants and locality are registration arguments from the loader.

## Success Criteria
- [ ] Registry tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/kernel/slots && make test`

## Risks
- Kernel types leak into the future SDK → package stays internal; the SDK gets its own types in Plan C.
