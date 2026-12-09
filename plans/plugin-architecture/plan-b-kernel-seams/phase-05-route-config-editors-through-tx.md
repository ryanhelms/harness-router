---
phase: 5
title: "route-config-editors-through-tx"
status: completed
priority: P1
effort: "1d"
depends_on: [4]
---

# Phase 5: Route the configuration editors through `Tx`

## Overview
Replace direct `config.yaml` reads and checks in the five editor files with `Tx` from the store's backend. Behaviour stays the same.

## Tests
- [ ] Existing pass unchanged: `internal/config` `rule_editor_test.go`, `routing_test.go`, `worktype_test.go`, `policy_acceptance_test.go`, `decision_headless_test.go`, `workspace_test.go`; `internal/ui` `server_test.go`, `policy_scope_test.go`, `decision_settings_test.go`, `work_types_test.go`; `internal/ingress/routing_editor_test.go`.
- [ ] Phase 4 characterization tests still pass.
- [ ] New, for `SaveDecisionPolicy` and `EditPolicy`: a backend that always conflicts returns `ErrRoutingConflict` and leaves receipt and policy untouched; the UI maps it to today's HTTP status.
- [ ] New: an editor cannot add a private path (the `decodeEditorConfig` check still runs).

## Files
- **Modify:** `internal/config/routing.go`, `rule_editor.go`, `worktype_store.go`, `policy_edit.go`, `decision_policy.go`

## Steps
1. Add the new tests.
2. Convert one file per commit in the order listed; run the Verify after each.
3. Keep `os.IsNotExist` handling in `decision_policy.go` working through the backend's not-found error.

## Success Criteria
- [ ] None of the five files mentions `config.yaml`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -race ./internal/config/... ./internal/ui ./internal/ingress ./cmd/harness-router && make test`

## Risks
- `CompleteSetup` removes a matching receipt before verifying → re-verification conflicts leave routing locked, as today; tests for that path stay in `setup_test.go`.
