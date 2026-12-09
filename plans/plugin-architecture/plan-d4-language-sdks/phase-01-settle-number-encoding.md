---
phase: 1
title: "settle-number-encoding"
status: pending
priority: P1
effort: "4h"
depends_on: []
---

# Phase 1: Settle what the vectors say about numbers and strings

## Overview
The three languages disagree where JSON is loose:
- JSON Schema 2020-12 counts `1.0` as an integer. Go's decoder rejects it for an `int64` field. JavaScript cannot tell `1.0` from `1` after `JSON.parse`.
- Python's `True` is an `int`.
- JavaScript loses precision above 2^53 − 1.
- `maxLength` counts code points. Go uses `utf8.RuneCountInString`; JavaScript's `length` counts UTF-16 units.

Proposed rule (an open decision until the user confirms):
- An integer on the wire has no fraction or exponent and lies within ±(2^53 − 1). Generated validators in every language apply that range to every integer, so no schema needs editing.
- `1.0` and `true` are not integers. Go and Python reject them.
- JavaScript cannot see `1.0`. Such cases are marked `"host_checked": true`: the Go kernel rejects them from a plugin in any language, and the TypeScript testkit skips them with that reason.
- String lengths count code points in every language.

## Tests (write first)
- [ ] New vector cases: `1.0`, `1e0`, `true` and 2^53 for an integer field; a string of 3 emoji against `maxLength: 3` (valid).
- [ ] `TestSDKVectors` accepts `host_checked` and refuses any other new case field.
- [ ] `TestIntegerSafeRange`: generated Go `Validate` refuses 2^53 for any integer field; codegen golden output shows the check.

## Files
- **Modify:** `sdk/conformance/v0.1/vectors.json`
- **Modify:** `sdk/tools/codegen/golang.go` (safe-range check on every integer)
- **Modify:** `sdk/tools/codegen/codegen_test.go`
- **Modify:** `packaging/sdk_vectors_test.go`

## Steps
1. Write the failing tests.
2. If the user picks "accept `1.0`" instead, change Go's generated `UnmarshalJSON` for integers and drop `host_checked`; this phase's file list stays the same.

## Success Criteria
- [ ] Codegen `-check`, vector and Go SDK tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^(TestSDKVectors|TestIntegerSafeRange)$' ./packaging ./sdk/tools/codegen) && grep -q -- '--- PASS: TestSDKVectors' <<<"$out" && grep -q -- '--- PASS: TestIntegerSafeRange' <<<"$out" && make test`

## Risks
- The range check changes generated Go code → `-check` shows the diff; values in range behave as before.
