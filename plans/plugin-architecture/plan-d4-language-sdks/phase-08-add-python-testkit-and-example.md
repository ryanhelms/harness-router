---
phase: 8
title: "add-python-testkit-and-example"
status: pending
priority: P1
effort: "1d"
depends_on: [2, 7]  # also D1 Phase 9 (labels.json)
---

# Phase 8: Add the Python testkit and an example voter

## Overview
- `testkit.py`: a fake host and broker that apply `labels.json` and run `vectors.json`.
- `sdk/examples/python/keyword-voter`: the keyword voter, with a `plugin.json` whose command is `python3 -I main.py`.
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
2. Run the example once through `sandbox.Command`, as Phase 5 does for Node.

## Success Criteria
- [ ] `unittest` and the conformance runner pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(cd sdk/python && PYTHONPATH=src python3 -m unittest discover -v -s tests -t . 2>&1) && grep -Eq '^test_labels_truth_table .* ok$' <<<"$out" && grep -Eq '^test_keyword_voter_conformance .* ok$' <<<"$out" && out=$(GOWORK=off go run -mod=readonly ./cmd/harness-router plugin conformance --contract voter.v1 -- python3 -I sdk/examples/python/keyword-voter/main.py) && grep -q '^PASS voter.v1' <<<"$out" && make test`

## Risks
- `python3 -I` ignores `PYTHONPATH`, so the example cannot import the SDK from the tree → the example's `main.py` adds the SDK `src/` path relative to itself; installed plugins vendor the SDK into their package.
