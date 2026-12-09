---
phase: 4
title: "wire-store-and-setup-to-backend"
status: completed
priority: P1
effort: "1d"
depends_on: [3]
---

# Phase 4: Wire `Store` and the setup transaction to the backend

## Overview
Give `Store` a backend and rebuild `setupTransaction` on `Tx`, so the editors in Phase 5 have something to commit through. Characterization tests go in first, against today's code.

## Tests (write first, must pass on today's code)
- [ ] Saving an unchanged routing draft keeps `config.yaml`'s inode and mtime (`routing.go:284-286`, `policy_edit.go:180-183`).
- [ ] While `decision-setup.lock` is held, a routing save blocks until release.
- [ ] Setup publish branches: unchanged bytes write only the receipt; changed bytes write bridge receipt, policy, compacted receipt; policy failure restores the prior receipt; with no prior receipt, failure removes the receipt.
- [ ] A zero-value `Store` (as built in `rules_config.go:53`, `config_command.go:80`, `main.go:51`, `adapters/command.go:227`) uses `FileBackend(home)`.

## Files
- **Modify:** `internal/config/config.go` (`Store.backend`, `Store.Backend(home)` falling back to `FileBackend(home)`)
- **Modify:** `internal/config/setup.go` (`setupTransaction` wraps a `Tx`; `publish` commits through it; delete its own `unchanged()` and target resolution)
- **Create:** `internal/config/characterization_test.go`
- **Modify:** `internal/config/setup_test.go` (publish branches)

## Steps
1. Add the characterization and publish-branch tests; confirm they pass on today's code.
2. Add the backend field with the zero-value fallback.
3. Build `setupTransaction` from `Backend.Begin`; keep the publish sequence byte-for-byte; replace `atomicChecked` on `config.yaml` with `Tx.Commit` and bare `unchanged()` calls with `Tx.Check`.

## Success Criteria
- [ ] `setupTransaction` no longer resolves paths or compares bytes itself.
- [ ] All tests from step 1 still pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/config/... ./internal/ui ./cmd/harness-router && make test`

## Risks
- Receipt and policy remain two writes → unchanged from today; Plan E revisits.
