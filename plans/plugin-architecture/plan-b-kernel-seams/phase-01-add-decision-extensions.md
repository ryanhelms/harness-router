---
phase: 1
title: "add-decision-extensions"
status: completed
priority: P1
effort: "4h"
depends_on: []
---

# Phase 1: Add decision extensions

## Overview
Give `router.Decision` and `telemetry.Event` a namespaced `Extensions` field, sanitized when recorded, so plugins can attach data without new kernel fields.

## Tests
- [ ] Event with a valid extension saved and read back from the store is semantically equal (`RawMessage` is compacted on marshal).
- [ ] A row written before this change (no `extensions` in `metadata`) loads with nil `Extensions`.
- [ ] In a batch, an event with invalid JSON, a bad key (outside `^[a-z][a-z0-9-]{0,62}$`) or an entry over 4 KiB loses only that entry, gains a recorded reason, and every other event in the batch persists.
- [ ] `decisionEvent` copies `Decision.Extensions` into the event (internal-package test).
- [ ] A private decision records no extensions (policy until Plan C defines one).

## Files
- **Modify:** `internal/router/router.go` (`Decision.Extensions map[string]json.RawMessage`, `json:"extensions,omitempty"`)
- **Modify:** `internal/telemetry/event.go` (`Event.Extensions`, `SanitizeExtensions`)
- **Modify:** `internal/telemetry/store.go` (`Record` sanitizes before batching) and `store_test.go`
- **Modify:** `internal/ingress/server.go` (`decisionEvent` copies it)
- **Create:** `internal/ingress/decision_event_test.go` (package `ingress`)

## Steps
1. Write the failing tests above.
2. Add the fields and `SanitizeExtensions`; call it in `Record`, so `persist` never sees invalid JSON.
3. Copy extensions in `decisionEvent`, skipping private decisions.

## Success Criteria
- [ ] New tests pass; no existing test changes; no `CREATE TABLE` change.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/telemetry ./internal/router ./internal/ingress && make test`

## Risks
- Prompt text placed in an extension → private decisions carry none; Plan C defines what plugins may record.
