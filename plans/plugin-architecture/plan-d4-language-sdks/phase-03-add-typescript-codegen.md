---
phase: 3
title: "add-typescript-codegen"
status: pending
priority: P1
effort: "1d"
depends_on: [1]
---

# Phase 3: Generate TypeScript typings and JavaScript validators

## Overview
Add `-ts-out sdk/typescript/src/gen` to codegen. For each schema file it writes:
- an ES module (`.js`) with one `validate<Type>(value)` per `$def`;
- a `.d.ts` file with the matching types.

No TypeScript compiler is needed. The generated validators:
- refuse unknown keys, missing required keys and `null` where the Go side does;
- match patterns as `new RegExp('^(?:' + p + ')$', 'u')`;
- count string length in code points (`[...s].length`);
- check integers with `Number.isSafeInteger`.

`-check` covers the generated files.

## Tests (write first)
- [ ] Golden test: `testdata/in` produces `testdata/out-ts` byte for byte.
- [ ] `TestTypeScriptValidatorsMatchVectors`: run with `node`, the generated validators accept and refuse exactly as `vectors.json` says, except `host_checked` cases. The test skips only if `node` is missing locally; CI has it.
- [ ] `-check` fails when a generated `.js` file is edited by hand.

## Files
- **Create:** `sdk/tools/codegen/typescript.go`
- **Modify:** `sdk/tools/codegen/main.go` (`-ts-out`)
- **Modify:** `sdk/tools/codegen/codegen_test.go`
- **Create:** `sdk/tools/codegen/testdata/out-ts/` (golden)
- **Modify:** `Makefile` (`CODEGEN_FLAGS` gains `-ts-out`)

Generated, not counted: `sdk/typescript/src/gen/`.

## Steps
1. Write the failing tests.
2. Emit nothing that needs a bundler: relative imports with `.js` extensions.

## Success Criteria
- [ ] Codegen tests and `-check` pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v ./sdk/tools/codegen) && grep -q -- '--- PASS: TestTypeScriptValidatorsMatchVectors' <<<"$out" && ! grep -q -- '--- SKIP: TestTypeScriptValidatorsMatchVectors' <<<"$out" && make test`

## Risks
- Regex dialects drift → the portable-pattern check already runs for every schema; the vector test exercises each pattern in Node.
