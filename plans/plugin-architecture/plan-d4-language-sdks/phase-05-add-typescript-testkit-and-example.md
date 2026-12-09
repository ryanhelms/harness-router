---
phase: 5
title: "add-typescript-testkit-and-example"
status: pending
priority: P1
effort: "1d"
depends_on: [2, 4]  # also D1 Phase 9 (labels.json)
---

# Phase 5: Add the TypeScript testkit and an example voter

## Overview
- `testkit.js`: a fake host and broker. It applies `labels.json` and runs `vectors.json` against an in-process plugin, as Go's `testkit` does.
- `sdk/examples/typescript/keyword-voter`: the keyword voter in JavaScript, with a `plugin.json` whose command is `node main.js`.
Phase 9 adds both to `make test-sdks` and CI.

## Tests (write first)
- [ ] `testLabelsTruthTable`: the testkit answers every row of `labels.json`.
- [ ] `testVectors`: the testkit runs every non-`host_checked` vector.
- [ ] `testKeywordVoterConformance`: the example passes the testkit.
- [ ] The conformance runner prints `PASS voter.v1` for the example.

## Files
- **Create:** `sdk/typescript/src/testkit.js`
- **Create:** `sdk/typescript/test/testkit.test.js`
- **Create:** `sdk/examples/typescript/keyword-voter/main.js`
- **Create:** `sdk/examples/typescript/keyword-voter/plugin.json`

## Steps
1. Write the failing tests.
2. Run the example once through `sandbox.Command` (D2 Phase 6) in a test, to catch a runtime that needs `socket(2)` or writes outside its scratch directory.

## Success Criteria
- [ ] `node --test` and the conformance runner pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(node --test --test-reporter=tap sdk/typescript/test/) && grep -q '^ok .* - testLabelsTruthTable' <<<"$out" && grep -q '^ok .* - testKeywordVoterConformance' <<<"$out" && ! grep -q '^not ok' <<<"$out" && out=$(GOWORK=off go run -mod=readonly ./cmd/harness-router plugin conformance --contract voter.v1 -- node sdk/examples/typescript/keyword-voter/main.js) && grep -q '^PASS voter.v1' <<<"$out" && make test`

## Risks
- Node needs a file the confinement denies → the test names the path; widen the read list only for system paths, never for the router home.
