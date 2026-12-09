---
phase: 6
title: "add-contract-schemas"
status: pending
priority: P1
effort: "1d"
depends_on: [4]
---

# Phase 6: Add the contract schemas and conformance vectors

## Overview
Define the four public contracts Plan C uses. Each contract is a set of methods with a request and reply schema. Add language-neutral vectors with valid and invalid cases.

## Tests (write first)
- [ ] Phase 4's schema test covers the new files, including `$ref` resolution.
- [ ] Every vector file names a contract and method, and each case has `value` and `valid`. Every contract has at least one invalid case per required field.

## Files
- **Create:** `sdk/schema/v0.1/contracts/generate.v1.schema.json` (`describe`: capability, models `{id, protocol, wire_model}`, voter hint; `admit`: prompt facts and candidates → kept candidates, readiness, extension; `run`: request and decision → action, text, status, job `{id, url}`, extension)
- **Create:** `sdk/schema/v0.1/contracts/imageworker.v1.schema.json` (`describe`: id, protocol, wire model, square sizes; `ready`; `render`: prompt, size, seed → PNG bytes as base64 or an error code)
- **Create:** `sdk/schema/v0.1/contracts/uipanel.v1.schema.json` (panel id, title, element name, asset list)
- **Create:** `sdk/schema/v0.1/contracts/operation.v1.schema.json` (group, actions, MCP tool descriptors, call and result)
- **Create:** `sdk/conformance/v0.1/vectors.json` (one file keyed by contract)

## Steps
1. Write the contracts from today's shapes: `config.ImageWorkerCapability`, `media.Request`, `operation.Call`, `internal/mcp/operations.go` tool rows.
2. `run` replies map one-to-one to `NativeResult` v1 (`action`, `text`, `job_id`, `job_url`), so the native wire format does not change.
3. Write the vectors, including the error-code enum for `render` (`queue_full`, `conflict`, `invalid`, `unavailable`).

## Success Criteria
- [ ] Schema tests pass; vectors cover every method.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && GOWORK=off go test -mod=readonly -run TestSDKSchema ./packaging && make test`

## Risks
- The `kernel.ui.panel` contract carries assets that only an in-process plugin can serve → the schema describes metadata only; Plan D adds an asset-fetch method.
