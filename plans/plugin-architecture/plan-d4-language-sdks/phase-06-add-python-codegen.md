---
phase: 6
title: "add-python-codegen"
status: pending
priority: P1
effort: "1d"
depends_on: [1]
---

# Phase 6: Generate Python types and validators

## Overview
Add `-py-out sdk/python/src/harness_router_sdk/gen` to codegen. For each schema file it writes a module with:
- a `TypedDict` per object type;
- a `validate_<type>(value)` function per `$def`, raising `ValidationError` with a JSON path.

Standard library only. The validators:
- refuse unknown keys, missing required keys and `None` where Go does;
- match patterns with `re.fullmatch` (never `re.match`);
- treat a value as an integer only if `type(v) is int` (not `bool`, not `float`), within ±(2^53 − 1);
- count string length with `len()` (code points).

`-check` covers the generated files.

## Tests (write first)
- [ ] Golden test: `testdata/in` produces `testdata/out-py` byte for byte.
- [ ] `TestPythonValidatorsMatchVectors`: run with `python3 -I`, the generated validators accept and refuse exactly as `vectors.json` says, `host_checked` cases included. The test skips only if `python3` is missing locally; CI has it.
- [ ] A pattern that `re.match` would accept on a prefix is refused.

## Files
- **Create:** `sdk/tools/codegen/python.go`
- **Modify:** `sdk/tools/codegen/main.go` (`-py-out`)
- **Modify:** `sdk/tools/codegen/codegen_test.go`
- **Create:** `sdk/tools/codegen/testdata/out-py/` (golden)
- **Modify:** `Makefile` (`CODEGEN_FLAGS` gains `-py-out`)

Generated, not counted: `sdk/python/src/harness_router_sdk/gen/`.

## Steps
1. Write the failing tests.
2. Target Python 3.10: no syntax newer than that.

## Success Criteria
- [ ] Codegen tests and `-check` pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v ./sdk/tools/codegen) && grep -q -- '--- PASS: TestPythonValidatorsMatchVectors' <<<"$out" && ! grep -q -- '--- SKIP: TestPythonValidatorsMatchVectors' <<<"$out" && make test`

## Risks
- Merge conflict with Phase 3 on `main.go`, `codegen_test.go` and the `Makefile` → merge one, rebase the other; the changes are additive.
