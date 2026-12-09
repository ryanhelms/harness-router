---
phase: 3
title: "create-sdk-schema"
status: completed
priority: P1
effort: "1d"
depends_on: []
---

# Phase 3: Create the SDK schema: common types, data types and RPC

## Overview
Write the source of truth for the SDK: shared types, the versioned data types the kernel host converts kernel types into, and the OpenRPC document for the process protocol (implemented in Plan D). Use only the keyword subset Phase 6's codegen supports.

## Tests (write first)
- [ ] `TestSDKSchemaFiles`: every `*.schema.json` parses, declares `"$schema": "https://json-schema.org/draft/2020-12/schema"`, and has a unique `$id` of the form `urn:harness-router:schema:0.1:<name>`.
- [ ] `TestSDKSchemaRefs`: every `$ref` resolves to a file and definition in `sdk/schema`.
- [ ] `TestSDKSchemaOpenRPC`: `openrpc.json` parses; every method's params and result `$ref` a schema definition.
- [ ] `data.schema.json` has no field for request bodies, credentials or paths outside the workspace.

## Files
- **Create:** `sdk/schema/v0.1/common.schema.json` (`Manifest`, `Tier`, `Openness`, `Label`, `Grant`, `Locality`, `SlotSpec`, `Error`)
- **Create:** `sdk/schema/v0.1/data.schema.json` (`Request` v1, `Decision` v1, `Event` v1, `Extensions`)
- **Create:** `sdk/schema/v0.1/openrpc.json` (`initialize`, `register`, `slot.call`, `host.state.get|put|delete`, `host.record`)
- **Create:** `packaging/sdk_schema_test.go`

## Steps
1. Write the tests; they fail because the directory is empty.
2. Write the schemas. Use only: `type`, `properties`, `required`, `additionalProperties: false`, `items`, `enum`, `const`, `minLength`, `maxLength`, `pattern`, `minimum`, `maximum`, `maxItems`, `$ref`, `$defs`, `description`. Patterns use anchors, character classes and bounded quantifiers only, so RE2, ECMA-262 and Python `re` agree.
3. Derive `Request`, `Decision` and `Event` from the fields a C1 or C2 contract uses. Keep kernel-only fields out.

## Success Criteria
- [ ] The schema tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestSDKSchema' ./packaging) && grep -q -- '--- PASS: TestSDKSchemaFiles' <<<"$out" && grep -q -- '--- PASS: TestSDKSchemaRefs' <<<"$out" && make test`

## Risks
- Data types copy kernel types too closely and freeze them → include only fields a contract uses; add more in later minor versions.
