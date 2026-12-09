---
phase: 6
title: "route-reload-and-watch-through-backend"
status: completed
priority: P1
effort: "4h"
depends_on: [5]
---

# Phase 6: Route reload, watch and the dashboard bootstrap through the backend

## Overview
Move the last direct `config.yaml` users: `Store.Reload`, `PrepareDashboard` and the daemon watcher.

## Tests
- [ ] Existing `internal/ingress/reload_test.go`, `cmd/harness-router/setup_test.go`, `cmd/harness-router/dashboard_test.go` and `internal/adapters` tests pass unchanged.
- [ ] An invalid policy from the backend calls `revokeActiveSetup()` and keeps the last snapshot.
- [ ] Fresh install: `detect`, `print-env` and `rules get` behave as today (`os.IsNotExist` paths).
- [ ] The watcher reloads once per change, including a receipt-only change.

## Files
- **Modify:** `internal/config/config.go` (`Reload` reads through the backend)
- **Modify:** `internal/config/setup.go` (`PrepareDashboard` uses `Tx`)
- **Modify:** `cmd/harness-router/main.go` (`watch` ranges over `Backend.Watch` plus the receipt-file stat)

## Steps
1. Add the new tests.
2. Convert `Reload`, then `PrepareDashboard`, then `watch`.

## Success Criteria
- [ ] The plan's DoD `config.yaml` grep passes.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/config/... ./internal/ingress ./internal/adapters ./cmd/harness-router && make test`

## Risks
- Reload timing changes → the file backend keeps the 1 s stat poll.
