---
phase: 11
title: "publish-typescript-sdk"
status: pending
priority: P2
effort: "4h"
depends_on: [5, 10]
---

# Phase 11: Publish `@ryanhelms/harness-router-sdk` to npm (ask first)

## Overview
**Blocked until approved:** publishing, the tag `sdk/typescript/v0.1.0`, `actions/setup-node` (or the alternative below), and, for trusted publishing, an npm upgrade in the workflow (`npm install -g npm@^11.5`). Node 20 and 22 ship npm 10, and trusted publishing needs npm 11.5 or later. Add a release workflow that runs on that tag:
1. Run `node --test --test-reporter=tap sdk/typescript/test/*.test.js` and the conformance runner.
2. Run `npm publish --provenance --access public` from `sdk/typescript`, with `id-token: write` for provenance.

The user first creates the `@ryanhelms` npm scope and either an automation token stored as a repository secret or npm trusted publishing for this workflow. Without `actions/setup-node`, the workflow uses the runner's preinstalled Node and writes `.npmrc` itself.

## Tests (pre-publish checks, no approval needed)
- [ ] `npm pack --dry-run` in `sdk/typescript` lists only `package.json`, `README.md`, `LICENSE` and `src/`.
- [ ] `package.json` has no dependency fields; `version` is `0.1.0`; `engines.node` is `>=20`.
- [ ] A clean install of the packed tarball into a temp directory runs the example voter through the conformance runner.

## Files
- **Create:** `.github/workflows/release-sdk-typescript.yml`
- **Create:** `sdk/typescript/README.md`

## Steps
1. Run the pre-publish checks.
2. **Ask first:** approve `actions/setup-node` or the alternative, and the npm upgrade or a stored automation token instead; push the tag `sdk/typescript/v0.1.0`; the workflow publishes. State that an npm version cannot be republished.
3. After publishing, install `@ryanhelms/harness-router-sdk@0.1.0` in an empty directory and run the example.

## Success Criteria
- [ ] Pre-publish checks pass; after approval, the published package installs and passes conformance.

## Verify
`cd ~/GitHub/ryanhelms/harness-router/sdk/typescript && out=$(npm pack --dry-run --json) && node -e 'const f=JSON.parse(process.argv[1])[0].files.map(x=>x.path); process.exit(f.every(p=>/^(package\.json|README\.md|LICENSE|src\/)/.test(p))?0:1)' "$out" && cd ../.. && make test-sdks`

## Risks
- A published version is permanent → `npm deprecate` and a patch release; review the file list before asking.
