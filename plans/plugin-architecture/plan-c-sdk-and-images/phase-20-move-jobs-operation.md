---
phase: 20
title: "move-jobs-operation"
status: pending
priority: P1
effort: "4h"
depends_on: [18]
---

# Phase 20: Move the `jobs` operation into the images plugin

## Overview
Wire `kernel.operation`. The built-in groups become kernel contributions. `images` contributes the `jobs` group. The MCP server is a separate stdio process that runs the CLI (`mcp.Serve`), and its tool catalog stays static: the four job tools stay listed and return the daemon's answer. The design namespaces plugin operations as `<plugin-id>.*`, but `jobs` keeps its public name so the CLI and MCP tools do not change; new image operations use `images.*`. Errors map to statuses through an operation error code, not `media` sentinels.

## Tests (write first)
- [ ] `jobs list|get|cancel|retry` over CLI, MCP and `/v1/operations` give the Phase 1 results and status codes.
- [ ] With images disabled: the `jobs` CLI and MCP calls return 503 "images is disabled"; `tools/list` is unchanged; nothing dereferences a nil manager.
- [ ] A second contribution of an existing group name fails at load.
- [ ] `internal/ingress` no longer imports the images `media` package; `ingress.Server.Media` is gone.

## Files
- **Modify:** `internal/operation/operation.go` (groups from contributions; error codes `not_found`, `conflict`, `queue_full`, `unavailable`, `invalid`)
- **Modify:** `internal/ingress/observation.go` (dispatch `jobs` through the slot)
- **Modify:** `internal/ingress/operations.go` (status from operation error codes; drop `media` errors)
- **Modify:** `internal/ingress/server.go` (drop `Media` and its `Close`)
- **Create:** `internal/plugins/private/images/operations.go`

## Steps
1. Write the failing tests.
2. Leave `internal/mcp` unchanged.
3. The plugin closes its manager when the loader shuts down.

## Success Criteria
- [ ] Operation, ingress, MCP and Phase 1 tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/operation ./internal/ingress ./internal/mcp ./internal/plugins/... ./cmd/harness-router && make test`

## Risks
- `cmd/harness-router/operations.go:160` defaults `jobs` to `list` → keep it; with images disabled, the call then returns the 503.
