---
phase: 12
title: "publish-python-sdk"
status: pending
priority: P2
effort: "4h"
depends_on: [8, 10]
---

# Phase 12: Publish `harness-router-sdk` to PyPI (ask first)

## Overview
**Blocked until approved:** publishing, the tag `sdk/python/v0.1.0`, the build tools (`build` and one backend, `setuptools` or `hatchling`) and `pypa/gh-action-pypi-publish`. Add a release workflow that runs on that tag:
1. Build the sdist and wheel.
2. Install the wheel in a fresh virtual environment and run the tests and the conformance runner against it.
3. Publish with PyPI trusted publishing (`id-token: write`), with no stored token.

The user first adds a PyPI trusted publisher for this repository, workflow and environment. The alternative to the build tools is a standard-library `zipfile` wheel writer in `scripts/`: no new tools, but more code to own.

## Tests (pre-publish checks, no approval needed)
- [ ] `pyproject.toml` has `dependencies = []`, `requires-python = ">=3.10"` and version `0.1.0`.
- [ ] No module under `src/harness_router_sdk` imports anything outside the standard library (checked with `sys.stdlib_module_names`).

## Files
- **Create:** `.github/workflows/release-sdk-python.yml`
- **Create:** `sdk/python/README.md`
- **Create:** `sdk/python/pyproject.toml` (`dependencies = []`; `[build-system]` after approval)

## Steps
1. Run the pre-publish checks.
2. **Ask first:** approve the build tools and the publish action (or the alternative); push the tag `sdk/python/v0.1.0`; the workflow publishes. State that a PyPI version cannot be replaced.
3. After publishing, `pip install harness-router-sdk==0.1.0` in a fresh virtual environment and run the example.

## Success Criteria
- [ ] Pre-publish checks pass; after approval, the published package installs and passes conformance.

## Verify
`cd ~/GitHub/ryanhelms/harness-router/sdk/python && python3 -I -c 'import ast,pathlib,sys; bad=[(p.name,n) for p in pathlib.Path("src/harness_router_sdk").rglob("*.py") for t in ast.walk(ast.parse(p.read_text())) if isinstance(t,(ast.Import,ast.ImportFrom)) and not getattr(t,"level",0) for n in ([a.name for a in t.names] if isinstance(t,ast.Import) else [t.module]) if n.split(".")[0] not in sys.stdlib_module_names and n.split(".")[0]!="harness_router_sdk"]; sys.exit(1 if bad else 0)' && cd ../.. && make test-sdks`

## Risks
- A published version is permanent → yank it and release a patch; review the sdist file list before asking.
