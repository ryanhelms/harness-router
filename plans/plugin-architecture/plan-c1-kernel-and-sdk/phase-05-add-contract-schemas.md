---
phase: 5
title: "add-contract-schemas"
status: completed
priority: P1
effort: "1d"
depends_on: [3]
---

# Phase 5: Add the contract schemas and conformance vectors

## Overview
Define the four public contracts C1 and C2 use. Each contract is a set of methods with a request and a reply schema. Add language-neutral vectors with valid and invalid cases.

## Tests (write first)
- [x] Phase 3's schema tests cover the new files, including `$ref` resolution.
- [x] `TestSDKVectors`: every vector names a contract and method, and each case has `value` and `valid`. Every contract has at least one invalid case per required field.

## Files
- **Create:** `sdk/schema/v0.1/contracts/generate.v1.schema.json`
  - `describe`: capability, models `{id, protocol, wire_model}`, voter hint `{yes, no}`, `gateway_refusal` (the HTTP 409 text the gateway answers for a local decision, or empty)
  - `admit`: prompt facts and candidates → kept candidates, readiness, extension
  - `run`: request and decision → action, text, status, job `{id, url}`, extension
- **Create:** `sdk/schema/v0.1/contracts/imageworker.v1.schema.json` (`describe`: id, protocol, wire model, square sizes; `ready`; `render`: prompt, size, seed → PNG bytes as base64, or an error code)
- **Create:** `sdk/schema/v0.1/contracts/uipanel.v1.schema.json` (panel id, title, element name, asset list, `receipt_read`)
- **Create:** `sdk/schema/v0.1/contracts/operation.v1.schema.json` (group, actions, call and result, error codes)
- **Create:** `sdk/conformance/v0.1/vectors.json` (one file, keyed by contract)

## Steps
1. Write the contracts from today's shapes: `config.ImageWorkerCapability`, `media.Request`, `operation.Call`, the `refuseGateway` text in `internal/ingress/native.go`.
2. `run` replies map one-to-one to `NativeResult` v1 (`action`, `text`, `job_id`, `job_url`), so the native wire format does not change.
3. Write the vectors, including the `render` error codes (`queue_full`, `conflict`, `invalid`, `unavailable`).

## Success Criteria
- [x] Schema tests pass; vectors cover every method.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestSDK' ./packaging) && grep -q -- '--- PASS: TestSDKVectors' <<<"$out" && make test`

## Risks
- `uipanel.v1` carries assets only an in-process plugin can serve → the schema holds metadata only; Plan D adds an asset-fetch method.
