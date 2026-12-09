---
phase: 9
title: "run-sdk-tests-in-ci"
status: pending
priority: P1
effort: "4h"
depends_on: [5, 8]
---

# Phase 9: Run the SDK tests and conformance in CI

## Overview
Add `make test-sdks`:
1. `node --test --test-reporter=tap sdk/typescript/test/*.test.js`;
2. `cd sdk/python && PYTHONPATH=src python3 -m unittest discover -v -s tests -t .`;
3. `plugin conformance --contract voter.v1` against the Go, TypeScript and Python example voters. Each example is first staged into a temp package with its SDK copied in, as Phases 5 and 8 do. Every `go` command in the target uses `GOWORK=off` and `-mod=readonly`.

CI runs this on `ubuntu-latest` only; the sandbox-facing Go tests already run on `macos-latest` through `make test-sandbox` (D3 Phase 3). It fails if `node` or `python3` is missing, with a message naming the tool. `make test` stays Go-only, so a Go change never needs Node locally. CI runs `make test-sdks` after `make test` on `ubuntu-latest` (Node is preinstalled; Python comes from the existing `setup-python` step).

## Tests (write first)
- [ ] `make test-sdks` exits 0 locally.
- [ ] Breaking one vector case in a copy of the TypeScript example makes `make test-sdks` exit non-zero (checked by hand once, noted in the pull request).

## Files
- **Modify:** `Makefile` (`test-sdks`)
- **Modify:** `.github/workflows/ci.yml` (run `make test-sdks`)

## Steps
1. Add the target and the CI step.
2. Print the Node and Python versions first, so CI logs show what ran.

## Success Criteria
- [ ] CI passes with the new step.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(make test-sdks 2>&1) && grep -c '^PASS voter.v1' <<<"$out" | grep -qx 3 && make test`

## Risks
- The runner image changes its preinstalled Node → the step prints the version; a pinned Node needs `actions/setup-node`, which is ask-first.
