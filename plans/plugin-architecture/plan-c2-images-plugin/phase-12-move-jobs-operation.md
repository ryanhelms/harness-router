---
phase: 12
title: "move-jobs-operation"
status: completed
priority: P1
effort: "4h"
depends_on: [10]
---

# Phase 12: Move the `jobs` operation into the images plugin

## Overview
Wire `kernel.operation`. The built-in groups become kernel contributions. `jobs` stays a statically reserved group in `operation`: the CLI checks `operation.Known` in its own process, and ingress rejects unknown groups. Its dispatch goes through `kernel.operation`, and with no contribution it returns 503 "images is disabled". The design namespaces plugin operations as `<plugin-id>.*`; `jobs` keeps its public name, and new image operations use `images.*`. The MCP server is a separate stdio process that runs the CLI, so its tool catalog stays static. Errors map to statuses through operation error codes, not `media` sentinels.

## Tests (write first)
- [x] `jobs list|get|cancel|retry` over CLI, MCP and `/v1/operations` give the Phase 1 results and status codes.
- [x] `TestJobsDisabled503`: with images disabled, the `jobs` CLI and MCP calls return 503 "images is disabled", not 400; `tools/list` is unchanged; nothing dereferences a nil manager.
- [x] A second contribution to an existing group fails at load.
- [x] `TestIngressNoMedia`: `internal/ingress` no longer imports the images `media` package; `ingress.Server.Media` is gone.

## Files
- **Modify:** `internal/operation/operation.go` (dispatch through contributions; `jobs` stays in `Known`; error codes `not_found`, `conflict`, `queue_full`, `unavailable`, `invalid`)
- **Modify:** `internal/ingress/observation.go` (dispatch `jobs` through the slot)
- **Modify:** `internal/ingress/operations.go` (status from error codes; drop `media` errors)
- **Modify:** `internal/ingress/server.go` (drop `Media` and its `Close`)
- **Create:** `internal/plugins/private/images/operations.go`

## Steps
1. Write the failing tests.
2. Leave `internal/mcp` and `cmd/harness-router/operations.go` unchanged.
3. The plugin closes its manager when the loader shuts down.

## Success Criteria
- [x] Operation, ingress, MCP and Phase 1 tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/operation ./internal/ingress ./cmd/harness-router) && grep -q -- '--- PASS: TestJobsDisabled503' <<<"$out" && grep -q -- '--- PASS: TestIngressNoMedia' <<<"$out" && make test`

## Risks
- A reserved group name in the kernel is a small leak of plugin knowledge → it is a name only, with no code; recorded in `decisions.md`.
