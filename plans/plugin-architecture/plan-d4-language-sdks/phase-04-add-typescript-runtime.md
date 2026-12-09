---
phase: 4
title: "add-typescript-runtime"
status: pending
priority: P1
effort: "1d"
depends_on: [3]
---

# Phase 4: Add the TypeScript runtime

## Overview
`@ryanhelms/harness-router-sdk` is an ES-module package with no dependencies (`"engines": {"node": ">=20"}`). Hand-written modules:
- `rpc.js`: the NDJSON JSON-RPC peer, with the same limits and error mapping as `sdk/go/rpc`.
- `serve.js`: `serve(plugin)` answers `initialize`, `register` and `slot.call` on stdin and stdout. The host object offers `state.get/put/delete`, `record` and `broker.call` for owned slots. `workspace()` rejects with "unavailable in 0.1".
- `index.d.ts`: typings for the hand-written API.

## Tests (write first)
- [ ] `testRpcFrameLimit` and `testRpcBidirectional`, mirroring the Go tests.
- [ ] `testServeInitialize`: schema `0.1` returns the manifest; `0.2` is refused.
- [ ] `testServeRefusesInvalidRequest`: an invalid `confirm_rule` never reaches the plugin.
- [ ] `testServeState`: state calls round-trip through a fake host.

## Files
- **Create:** `sdk/typescript/package.json` (no `dependencies` or `devDependencies`; `"files"` lists `src/`)
- **Create:** `sdk/typescript/src/rpc.js`
- **Create:** `sdk/typescript/src/serve.js`
- **Create:** `sdk/typescript/src/index.d.ts`
- **Create:** `sdk/typescript/test/runtime.test.js`

## Steps
1. Write the failing tests with `node:test` and `node:assert`.
2. Never write a frame body to stderr.

## Success Criteria
- [ ] `node --test` passes on the Node that `ubuntu-latest` ships (22 or later) and on the developer's Node. Node 21 and later read a bare directory as a module, so every run names the `test/*.test.js` glob.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(node --test --test-reporter=tap sdk/typescript/test/*.test.js) && grep -q '^ok .* - testServeInitialize' <<<"$out" && grep -q '^ok .* - testServeRefusesInvalidRequest' <<<"$out" && ! grep -q '^not ok' <<<"$out" && make test`

## Risks
- Node's stdout is asynchronous when piped → `serve` writes through one queue and flushes before exit; a test pipes 1 000 replies and counts them.
