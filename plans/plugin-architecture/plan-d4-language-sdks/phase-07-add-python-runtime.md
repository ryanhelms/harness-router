---
phase: 7
title: "add-python-runtime"
status: pending
priority: P1
effort: "1d"
depends_on: [6]
---

# Phase 7: Add the Python runtime

## Overview
`harness-router-sdk` (import `harness_router_sdk`), standard library only, Python 3.10 or later:
- `rpc.py`: the NDJSON JSON-RPC peer, with the same limits and error mapping as `sdk/go/rpc`. It reads from `sys.stdin.buffer` with a bounded `readline`.
- `serve.py`: `serve(plugin)` answers `initialize`, `register` and `slot.call`. The host offers `state.get/put/delete`, `record` and `broker.call` for owned slots. `workspace()` raises "unavailable in 0.1".
- `tests/__init__.py`: empty. `unittest discover -s tests -t .` refuses a start directory that is not importable.
- No `pyproject.toml` yet: tests run from the source tree with `python3 -m unittest`, so Phase 12 creates it.

## Tests (write first)
- [ ] `test_rpc_frame_limit` and `test_rpc_bidirectional`, mirroring the Go tests.
- [ ] `test_serve_initialize`: `0.1` returns the manifest; `0.2` is refused.
- [ ] `test_serve_refuses_invalid_request`.
- [ ] `test_serve_state`.
- [ ] `test_syntax_310`.

## Files
- **Create:** `sdk/python/src/harness_router_sdk/__init__.py`
- **Create:** `sdk/python/src/harness_router_sdk/rpc.py`
- **Create:** `sdk/python/src/harness_router_sdk/serve.py`
- **Create:** `sdk/python/tests/__init__.py` (empty)
- **Create:** `sdk/python/tests/test_runtime.py`

## Steps
1. Write the failing tests with `unittest`.
2. Flush stdout after every frame; never print a frame body to stderr.

## Success Criteria
- [ ] Tests pass on the Python 3 that `ubuntu-latest` ships and on the developer's Python. `test_syntax_310` parses every module with `ast.parse(..., feature_version=(3, 10))`, so the 3.10 floor is checked without a second interpreter.

## Verify
`cd ~/GitHub/ryanhelms/harness-router/sdk/python && out=$(PYTHONPATH=src python3 -m unittest discover -v -s tests -t . 2>&1) && grep -Eq '^test_serve_initialize .* ok$' <<<"$out" && grep -Eq '^test_serve_refuses_invalid_request .* ok$' <<<"$out" && cd ../.. && make test`

## Risks
- `PYTHONPATH` makes tests differ from an installed package → Phase 12 installs the built wheel in a fresh virtual environment and reruns the tests.
