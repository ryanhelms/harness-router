---
title: "Plan D4: TypeScript and Python SDKs and the process conformance runner"
status: pending
goal: "TypeScript and Python plugins are generated from the same schema, serve the same protocol, and pass `harness-router plugin conformance -- <cmd>` in CI; the packages are published only after approval."
created: 2026-12-08
mode: default
tdd: true
---

# Plan D4: TypeScript and Python SDKs and the process conformance runner

## Goal
TypeScript and Python plugins are generated from the same schema, serve the same protocol, and pass `harness-router plugin conformance -- <cmd>` in CI. Tags and packages are published only after approval.

## Approach
Entry: D2 Phase 3 (process host), D3 Phase 4 (confinement), D1 Phase 2 (`voter.v1`) and D1 Phase 12 (the language-neutral `labels.json`). Design phase 7, SDK half. First settle what the shared vectors say where the languages disagree on numbers. Then add the process conformance runner and prove it on the Go example. Each language then gets codegen, a hand-written runtime (NDJSON peer, `serve`, `testkit`) and an example voter that passes the runner. Both SDKs have **no runtime or development dependencies**: the TypeScript SDK ships ES modules in JavaScript with generated and hand-written `.d.ts` typings, tested with `node:test`; the Python SDK is standard library only, tested with `unittest`. Examples import the SDK from inside their own package: every run stages a temp package with the SDK copied in, because a confined plugin reads only its own package. The last three phases tag and publish, each ask-first. Plans: D1 `../plan-d1-shadow-mode/plan.md`, D2 `../plan-d2-process-host/plan.md`, D3 `../plan-d3-sandbox-locality/plan.md`.

## Success Criteria
- [ ] One `vectors.json` and one `labels.json` drive the Go, TypeScript and Python testkits with the same answers.
- [ ] `plugin conformance --contract voter.v1 -- <cmd>` passes for the Go, TypeScript and Python example voters, in CI.
- [ ] `sdk/typescript/package.json` lists no dependencies; `sdk/python` imports only the standard library.

## Definition of Done
- test_suite_passes: make -C ~/GitHub/ryanhelms/harness-router test
- cmd_exits_zero: make -C ~/GitHub/ryanhelms/harness-router test-sdks
- shell: cd ~/GitHub/ryanhelms/harness-router && out=$(make test-sdks 2>&1) && grep -c '^PASS voter.v1' <<<"$out" | grep -qx 3
- shell: cd ~/GitHub/ryanhelms/harness-router && node -e 'const p=require("./sdk/typescript/package.json"); process.exit(p.dependencies||p.devDependencies||p.peerDependencies ? 1 : 0)'

Phases 10–12 (tags and publishing) are outside the DoD: each needs approval first.

## Test Seams
- `node --test --test-reporter=tap sdk/typescript/test/*.test.js` - the Node on `ubuntu-latest`; always a file glob, never a bare directory (Node 21 and later load a directory as a module) - none
- `cd sdk/python && PYTHONPATH=src python3 -m unittest discover -v -s tests -t .` - the CI Python; `tests/__init__.py` must exist; a syntax test checks the 3.10 floor - none
- `make test-sdks` (Phase 9) - runs both, then the conformance runner on all three examples - Node and Python on `PATH`

## Out of Scope
- Typed broker helpers (for example a typed `images.worker` call): no D plugin calls another plugin's slot. Plan E.
- `plugin new` templates and `plugin dev` hot reload: Plan E. A compatibility matrix per release: after the first published versions.

## Dependencies needing approval
Runtime and tests: none. Only the publish phases need new tools; each is blocked until approved:
- **Phase 11 (npm):** `actions/setup-node` (to set the registry and provenance in CI). Alternative: the runner's preinstalled Node with a hand-written `.npmrc`. For trusted publishing, also `npm install -g npm@^11.5` in the workflow (Node 20 and 22 ship npm 10); alternative: a stored automation token.
- **Phase 12 (PyPI):** `build` (PyPA build frontend), one build backend (`setuptools` or `hatchling`) and `pypa/gh-action-pypi-publish`. Alternative: a stdlib `zipfile` wheel writer in `scripts/` (more code to own).
- **Optional, any phase:** `typescript` as a dev dependency, only if the SDK should be written in `.ts` or type-check its `.d.ts` files. Default: not used.

The user also sets up: the `@ryanhelms` npm scope and a token or npm trusted publishing; a PyPI trusted publisher for this repository and workflow.

## Phases

| # | Phase | Status | Depends on | Effort |
|---|---|---|---|---|
| 1 | [settle-number-encoding](phase-01-settle-number-encoding.md) | pending | - | 4h |
| 2 | [add-process-conformance-runner](phase-02-add-process-conformance-runner.md) | pending | 1, D2-3, D3-4 | 1d |
| 3 | [add-typescript-codegen](phase-03-add-typescript-codegen.md) | pending | 1 | 1d |
| 4 | [add-typescript-runtime](phase-04-add-typescript-runtime.md) | pending | 3 | 1d |
| 5 | [add-typescript-testkit-and-example](phase-05-add-typescript-testkit-and-example.md) | pending | 2, 4, D1-12 | 1d |
| 6 | [add-python-codegen](phase-06-add-python-codegen.md) | pending | 1 | 1d |
| 7 | [add-python-runtime](phase-07-add-python-runtime.md) | pending | 6 | 1d |
| 8 | [add-python-testkit-and-example](phase-08-add-python-testkit-and-example.md) | pending | 2, 7, D1-12 | 1d |
| 9 | [run-sdk-tests-in-ci](phase-09-run-sdk-tests-in-ci.md) | pending | 5, 8 | 4h |
| 10 | [tag-sdk-go-and-schema](phase-10-tag-sdk-go-and-schema.md) (ask first) | pending | 9, D3-10 | 4h |
| 11 | [publish-typescript-sdk](phase-11-publish-typescript-sdk.md) (ask first) | pending | 5, 10 | 4h |
| 12 | [publish-python-sdk](phase-12-publish-python-sdk.md) (ask first) | pending | 8, 10 | 4h |

Parallel waves (no shared files within a wave): {1} → {2, 3} → {4, 6} → {5, 7} → {8} → {9} → {10} → {11, 12}. Phases 3 and 6 both touch the codegen `main.go`, `codegen_test.go` and `Makefile`: merge one, then rebase the other.

## Constraints
- Go: `GOWORK=off`, `-mod=readonly`, Go 1.27.3 for every `go` command, including `TestMain` builds; no new modules. The packages declare Node 20 or later and Python 3.10 or later; CI tests one version of each.
- Generated files are committed and covered by `codegen -check`. Patterns stay in the RE2, ECMA-262 and Python `re` subset.

## Risks
- A tag or a published version is permanent → each publish phase runs an API review before asking; fixes ship as new versions with `retract` (Go) or deprecation (npm, PyPI).

## References
- Design: `design/plugin-architecture.md` (SDK, Versions and releases, Developer tools) · `../decisions.md` · C1 codegen: `../plan-c1-kernel-and-sdk/phase-06-add-codegen.md`
