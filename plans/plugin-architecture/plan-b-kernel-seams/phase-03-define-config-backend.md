---
phase: 3
title: "define-config-backend"
status: completed
priority: P1
effort: "1d"
depends_on: []
---

# Phase 3: Define the configuration backend

## Overview
Add the backend interface, a file backend that reproduces today's `setupTransaction` checks exactly, and a reusable contract suite. No caller uses it yet, so this phase temporarily duplicates `unchanged()` and the target resolution; Phase 4 deletes the copies.

## Interface
```go
type Backend interface {
    Begin(ctx context.Context, k Key) (Tx, error)      // takes decision-setup.lock for the file backend
    Read(ctx context.Context, k Key) (Document, error)
    Write(ctx context.Context, k Key, raw []byte, expect string) (Document, error)
    Watch(ctx context.Context, keys ...Key) (<-chan Key, error)
    Capabilities() Caps
}
type Tx interface {
    Raw() []byte; Fresh() bool
    Check() error                            // today's unchanged(): bytes, resolved target, fresh state
    Commit(ctx context.Context, raw []byte) error // unchanged bytes: Check only, no rename
    Close() error                            // releases the lock
}
```
Update `design/plugin-architecture.md` to this interface (adds `Begin`, `Check`, `Fresh`).

## Tests
- [ ] Contract (`backendtest.Run(t, newBackend)`): fresh install `Read` returns an error for which both `os.IsNotExist` and `errors.Is(err, config.ErrNotFound)` hold.
- [ ] Write then read returns the bytes; stale `expect` gives `ErrRoutingConflict`.
- [ ] `Begin` blocks while another holder has `decision-setup.lock`; `Close` releases it.
- [ ] Bytes changed between `Begin` and `Commit` give `ErrRoutingConflict`.
- [ ] A symlink retargeted to a file with identical bytes gives `ErrRoutingConflict`.
- [ ] A file that appears after a fresh `Begin` gives `ErrRoutingConflict`.
- [ ] `Commit` with unchanged bytes leaves inode and mtime unchanged.
- [ ] Symlinked `config.yaml` is written through to its target; files are mode 0600.
- [ ] `Watch` emits once after a change and never when nothing changed.

## Files
- **Create:** `internal/config/backend.go` (interfaces, `Key`, `Caps`, `ErrNotFound`)
- **Create:** `internal/config/backend_file.go`
- **Create:** `internal/config/backendtest/contract.go` (non-test package, reusable by Plan C's `testkit`)
- **Create:** `internal/config/backend_file_test.go` (runs the contract)
- **Modify:** `design/plugin-architecture.md` (interface)

## Steps
1. Write the contract and run it against a stub that fails.
2. Implement the file backend: lock via the existing `lockDecisionSetup`, target via `EvalSymlinks`, writes via `atomicChecked`, not-found as `*fs.PathError` wrapping `fs.ErrNotExist` and `ErrNotFound`.
3. Implement `Watch` with the 1 s `os.Stat` comparison from `main.go:watch`.

## Success Criteria
- [ ] Contract passes for the file backend.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/config/... && make test`

## Risks
- Duplicated check logic drifts before Phase 4 → Phase 4's success criterion requires deleting `setupTransaction`'s copies.
