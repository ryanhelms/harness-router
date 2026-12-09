---
phase: 8
title: "add-python-testkit-and-example"
status: pending
priority: P1
effort: "1d"
depends_on: [2, 7]  # also D1 Phase 12 (labels.json)
---

# Phase 8: Add the Python testkit and an example voter

## Overview
- `testkit.py`: a fake host and broker that apply `labels.json` and run `vectors.json`.
- `sdk/examples/python/keyword-voter`: the keyword voter, with a `plugin.json` whose command is `python3 -I main.py`. It imports `harness_router_sdk` from its own directory, never from a path outside it. A confined plugin may read only its own package, so every run first stages a temp package: the example plus a copy of `sdk/python/src/harness_router_sdk`, as an installed plugin would ship it. `python3 -I` still puts the script's own directory on `sys.path`.
Phase 9 adds both to `make test-sdks` and CI.

## Tests (write first)
- [ ] `test_labels_truth_table`.
- [ ] `test_vectors`: every vector, `host_checked` cases included.
- [ ] `test_keyword_voter_conformance`.
- [ ] The conformance runner prints `PASS voter.v1` for the example.

## Files
- **Create:** `sdk/python/src/harness_router_sdk/testkit.py`
- **Create:** `sdk/python/tests/test_testkit.py`
- **Create:** `sdk/examples/python/keyword-voter/main.py`
- **Create:** `sdk/examples/python/keyword-voter/plugin.json`

## Steps
1. Write the failing tests.
2. The conformance run goes through the confined process host (D3 Phase 4), as in Phase 5. Never widen confinement for conformance.

## Success Criteria
- [ ] `unittest` and the conformance runner pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(cd sdk/python && PYTHONPATH=src python3 -m unittest discover -v -s tests -t . 2>&1) && grep -Eq '^test_labels_truth_table .* ok$' <<<"$out" && grep -Eq '^test_keyword_voter_conformance .* ok$' <<<"$out" && d=$(mktemp -d) && cp -R sdk/examples/python/keyword-voter/. "$d" && cp -R sdk/python/src/harness_router_sdk "$d/" && out=$(GOWORK=off go run -mod=readonly ./cmd/harness-router plugin conformance --contract voter.v1 -- python3 -I "$d/main.py") && grep -q '^PASS voter.v1' <<<"$out" && make test`

## Risks
- A developer runs the example straight from the tree and the import fails → the README says to stage it first, and `make test-sdks` (Phase 9) shows how.
