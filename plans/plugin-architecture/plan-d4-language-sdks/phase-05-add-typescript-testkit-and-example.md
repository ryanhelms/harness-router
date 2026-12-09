---
phase: 5
title: "add-typescript-testkit-and-example"
status: pending
priority: P1
effort: "1d"
depends_on: [2, 4]  # also D1 Phase 12 (labels.json)
---

# Phase 5: Add the TypeScript testkit and an example voter

## Overview
- `testkit.js`: a fake host and broker. It applies `labels.json` and runs `vectors.json` against an in-process plugin, as Go's `testkit` does.
- `sdk/examples/typescript/keyword-voter`: the keyword voter in JavaScript, with a `plugin.json` whose command is `node main.js`. It imports the SDK by package name, `@ryanhelms/harness-router-sdk`, never by a path outside its own directory. A confined plugin may read only its own package, so every run first stages a temp package: the example plus a copy of `sdk/typescript` under `node_modules/`, as an installed plugin would ship it.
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
2. The conformance run goes through the confined process host (D3 Phase 4), so it also catches a runtime that needs `socket(2)` or reads outside its package. Never widen confinement for conformance.

## Success Criteria
- [ ] `node --test` and the conformance runner pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(node --test --test-reporter=tap sdk/typescript/test/*.test.js) && grep -q '^ok .* - testLabelsTruthTable' <<<"$out" && grep -q '^ok .* - testKeywordVoterConformance' <<<"$out" && ! grep -q '^not ok' <<<"$out" && d=$(mktemp -d) && cp -R sdk/examples/typescript/keyword-voter/. "$d" && mkdir -p "$d/node_modules/@ryanhelms" && cp -R sdk/typescript "$d/node_modules/@ryanhelms/harness-router-sdk" && out=$(GOWORK=off go run -mod=readonly ./cmd/harness-router plugin conformance --contract voter.v1 -- node "$d/main.js") && grep -q '^PASS voter.v1' <<<"$out" && make test`

## Risks
- Node needs a file the confinement denies → the run names the path; the read list grows only for system paths and the resolved interpreter prefix, never for one plugin or the router home.
